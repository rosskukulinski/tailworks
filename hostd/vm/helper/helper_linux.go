//go:build linux

// Package helper is tw-vmhelper's server: the privileged half of the
// microVM tier. tw-hostd runs as a normal user and asks the helper (over
// a root-owned unix socket, authorized by peer uid; a sandboxed workload
// process is refused whatever its uid) to boot each VM. The helper:
//
//   - creates the VM's network namespace, its bridge and Firecracker's TAP
//     (owned by the jail uid), opens hostd's TAP and passes its fd back;
//   - builds the jail: a chroot per VM holding only the kernel, the
//     read-only rootfs, the config drive, the volume's device node and the
//     vsock socket, and runs Firecracker through the jailer with a
//     dedicated uid/gid, cgroups v2 cpu.max/memory.max, and Firecracker's
//     default seccomp filters;
//   - attaches the workload's persistent volume: a LUKS2 image opened with
//     dm-crypt on the host (the key comes from hostd, which gets it from
//     mgmt custody, fenced by the lease epoch), so the guest only ever
//     sees plaintext ext4 on /dev/vdc and never a key; a volume is
//     attached to at most one VM, and never at an older epoch than the
//     newest it has been attached at;
//   - tears all of it down when the VM exits or hostd hangs up.
//
// It never opens a path a client names: clients pass open file
// descriptors (SCM_RIGHTS) for the kernel, rootfs, config drive, console
// log and volume image, and the Firecracker and jailer binaries come from
// the helper's own root-owned config.
package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
	"github.com/rosskukulinski/tailworks/internal/procsb"
	"golang.org/x/sys/unix"
)

// Config configures a helper.
type Config struct {
	// AllowedUIDs may connect. Empty means root only.
	AllowedUIDs []int  `json:"allowedUIDs"`
	Firecracker string `json:"firecracker"`
	Jailer      string `json:"jailer"`
	// JailBase holds the per-VM chroots (must allow device nodes: not
	// /run or /tmp, which are nodev on most distros).
	JailBase string `json:"jailBase"`
	// StateDir keeps the volume epoch fence (volumes.json).
	StateDir string `json:"stateDir"`
	// UIDBase: VM slot n runs as uid/gid UIDBase+n.
	UIDBase int `json:"uidBase"`
	MaxVMs  int `json:"maxVMs"`
	// MaxConns caps the connections served at once (one per VM, one per
	// base snapshot, pings). 0: MaxVMs + 64.
	MaxConns int `json:"maxConns,omitempty"`
	// Instance distinguishes helpers sharing a host (resource names are
	// "tw<Instance>-<slot>"; startup cleanup only touches its own).
	Instance string `json:"instance"`
	// CgroupParent (relative to the cgroup2 mount) holds the per-VM
	// cgroups. "" = the service's delegated subtree under systemd, else
	// "tw-vm<Instance>".
	CgroupParent string `json:"cgroupParent"`
	// MemOverheadMiB is added to guest memory for memory.max (default 256).
	MemOverheadMiB int          `json:"memOverheadMiB"`
	Log            *slog.Logger `json:"-"`
}

// DefaultConfig is the system helper's configuration.
func DefaultConfig() Config {
	return Config{Firecracker: "/usr/local/libexec/tailworks/firecracker", Jailer: "/usr/local/libexec/tailworks/jailer",
		JailBase: "/var/lib/tailworks-vm/jail", StateDir: "/var/lib/tailworks-vm", UIDBase: 3900000000, MaxVMs: 1024, Instance: "s"}
}

// Server is a running helper.
type Server struct {
	cfg    Config
	log    *slog.Logger
	cgroup string

	// sandboxed judges a connecting process by pid (nil: procsb.Confined).
	// Tests inject it.
	sandboxed func(pid int) bool

	mu    sync.Mutex
	slots map[int]bool
	vols  volumeStore
	conns map[*net.UnixConn]bool
	wg    sync.WaitGroup
	// connection limits (conncap_linux.go): served connections, refusals
	// in flight per uid, and the first-packet deadline (0: the default).
	serving     int
	refusing    map[int]int
	firstPacket time.Duration
	// running VMs by jail ID, and base snapshots by ID (each owned by the
	// connection that made it)
	sessions map[string]*session
	bases    map[string]*base
	baseSeq  int
}

// base is a base snapshot (snapshot-base): root-only files under
// StateDir/snapshots/<id>, removed when its owner connection closes.
type base struct {
	id, dir, state, mem, config string
	uid                         int
	hugePages                   bool
	owner                       *net.UnixConn
	nonzero                     []uint64 // 4 KiB pages of mem that aren't all zero (uffd prefetch)
}

func (s *Server) register(sess *session) {
	s.mu.Lock()
	s.sessions[sess.id] = sess
	s.mu.Unlock()
}

func (s *Server) unregister(sess *session) {
	s.mu.Lock()
	if s.sessions[sess.id] == sess {
		delete(s.sessions, sess.id)
	}
	s.mu.Unlock()
}

func (s *Server) lookupBase(uid int, id string) *base {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b := s.bases[id]; b != nil && b.uid == uid {
		return b
	}
	return nil
}

// dropBases removes the base snapshots owned by c (it hung up). Restored
// VMs that are still running keep their own uffd mapping of the memory
// file (unlinking doesn't free it until they exit).
func (s *Server) dropBases(c *net.UnixConn) {
	s.mu.Lock()
	var drop []*base
	for id, b := range s.bases {
		if b.owner == c {
			drop = append(drop, b)
			delete(s.bases, id)
		}
	}
	s.mu.Unlock()
	for _, b := range drop {
		os.RemoveAll(b.dir)
		s.log.Info("base snapshot removed", "base", b.id)
	}
}

// New prepares a helper: checks its binaries, sets up the cgroup parent
// and removes anything a previous instance left behind.
func New(cfg Config) (*Server, error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("tw-vmhelper must run as root")
	}
	d := DefaultConfig()
	if cfg.Firecracker == "" {
		cfg.Firecracker = d.Firecracker
	}
	if cfg.Jailer == "" {
		cfg.Jailer = d.Jailer
	}
	if cfg.JailBase == "" {
		cfg.JailBase = d.JailBase
	}
	if cfg.StateDir == "" {
		cfg.StateDir = d.StateDir
	}
	if cfg.UIDBase == 0 {
		cfg.UIDBase = d.UIDBase
	}
	if cfg.MaxVMs == 0 {
		cfg.MaxVMs = d.MaxVMs
	}
	if cfg.MemOverheadMiB == 0 {
		cfg.MemOverheadMiB = 256
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	for _, p := range []string{cfg.Firecracker, cfg.Jailer} {
		st, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !st.Mode().IsRegular() || st.Mode()&0o111 == 0 {
			return nil, fmt.Errorf("%s is not an executable file", p)
		}
	}
	for _, b := range []string{"ip", "cryptsetup", "losetup", "mkfs.ext4"} {
		if _, err := exec.LookPath(b); err != nil {
			return nil, fmt.Errorf("%s not found (install iproute2, cryptsetup-bin, util-linux, e2fsprogs)", b)
		}
	}
	if err := os.MkdirAll(cfg.JailBase, 0o711); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, log: cfg.Log, slots: map[int]bool{}, conns: map[*net.UnixConn]bool{}, sessions: map[string]*session{}, bases: map[string]*base{}}
	s.vols = newVolumes(filepath.Join(cfg.StateDir, "volumes.json"))
	cg, err := s.setupCgroup()
	if err != nil {
		return nil, fmt.Errorf("cgroup: %w", err)
	}
	s.cgroup = cg
	s.cleanupStale()
	return s, nil
}

func (s *Server) prefix() string { return "tw" + s.cfg.Instance + "-" }

// Serve accepts connections on ln until it is closed.
func (s *Server) Serve(ln *net.UnixListener) error {
	for {
		c, err := ln.AcceptUnix()
		if err != nil {
			return err
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.serveConn(c)
		}()
	}
}

// Close stops every VM (hanging up every session) and waits.
func (s *Server) Close() {
	s.mu.Lock()
	for c := range s.conns {
		c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
	if s.cgroup == "tw-vm"+s.cfg.Instance { // our own parent (not systemd's delegated subtree)
		os.Remove(filepath.Join("/sys/fs/cgroup", s.cgroup)) // rmdir: only if empty
	}
}

// peerCred is the connecting process's uid and pid (SO_PEERCRED: fixed
// when it connected).
func peerCred(c *net.UnixConn) (uid, pid int, err error) {
	rc, err := c.SyscallConn()
	if err != nil {
		return -1, 0, err
	}
	var cred *unix.Ucred
	var cerr error
	rc.Control(func(fd uintptr) { cred, cerr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	if cerr != nil {
		return -1, 0, cerr
	}
	return int(cred.Uid), int(cred.Pid), nil
}

func (s *Server) allowed(uid int) bool {
	if uid == 0 {
		return true
	}
	return slices.Contains(s.cfg.AllowedUIDs, uid)
}

// sandboxedPeer reports whether the connecting process carries a
// sandbox's marks (no_new_privs and a seccomp filter). The uid alone does
// not say the peer is tw-hostd: process-tier workloads run as hostd's
// user, and one that keeps unix sockets (a Node app in unix-listen mode)
// can connect here on a kernel whose Landlock does not restrict
// unix-socket connects. The marks are for life (filters are inherited and
// never removed) and hostd carries neither, so the helper refuses a marked
// peer as hostd's own sockets do (procsb.Guard). An unknown pid counts as
// marked.
func (s *Server) sandboxedPeer(pid int) bool {
	if s.sandboxed != nil {
		return s.sandboxed(pid)
	}
	return procsb.Confined(pid)
}

// refuse answers a connection the helper won't serve; the caller then hangs
// up. The peer's first packet, if it sent one (a ping from tw doctor), is
// consumed unparsed first: a unix socket closed with unread data resets the
// connection, and the peer would read the reset instead of the refusal.
// Its fds, if any, are discarded by the kernel. A peer that sends nothing
// waits out a short deadline.
func (s *Server) refuse(c *net.UnixConn, code, msg string) {
	helperapi.WriteResponse(c, helperapi.Response{Code: code, Error: msg})
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	c.Read(make([]byte, 1)) // SOCK_SEQPACKET: the rest of the packet is dropped
}

func errResp(op string, err error) helperapi.Response {
	var he *helperapi.Err
	if errors.As(err, &he) {
		return helperapi.Response{Re: op, Code: he.Code, Error: he.Msg}
	}
	return helperapi.Response{Re: op, Code: helperapi.CodeInternal, Error: err.Error()}
}

func herr(code, format string, a ...any) error {
	return &helperapi.Err{Code: code, Msg: fmt.Sprintf(format, a...)}
}

func closeAll(fds []int) {
	for _, fd := range fds {
		unix.Close(fd)
	}
}

func (s *Server) serveConn(c *net.UnixConn) {
	// Deferred first so it runs last, after the cleanups below: a panic
	// fails this connection's session, never the helper (security/LOOP.md I8).
	defer s.recoverConn(c)
	s.mu.Lock()
	s.conns[c] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
		s.dropBases(c)
		c.Close()
	}()
	uid, pid, err := peerCred(c)
	if err != nil {
		return
	}
	// Decide before reading anything: a peer the helper won't serve gets
	// one refusal, and none of its bytes are parsed; one uid gets at most
	// maxRefusingPerUID refusals in flight (conncap_linux.go).
	if code, msg := s.admit(uid, pid); code != "" {
		if !s.beginRefusal(uid) {
			return
		}
		defer s.endRefusal(uid)
		s.log.Warn("helper connection refused", "uid", uid, "pid", pid, "code", code, "reason", msg)
		s.refuse(c, code, msg)
		return
	}
	defer s.unadmit()
	var vm *session
	defer func() {
		if vm != nil {
			vm.stop()
			<-vm.done
		}
	}()
	// The first packet must come within firstPacketWait (hostd sends it
	// right after connecting); after it the connection idles for its VM's
	// lifetime.
	c.SetReadDeadline(time.Now().Add(s.firstPacketWait()))
	for first := true; ; first = false {
		req, fds, err := helperapi.ReadRequest(c)
		if err != nil {
			if first && errors.Is(err, os.ErrDeadlineExceeded) {
				s.log.Warn("helper client sent nothing; dropped", "uid", uid, "pid", pid)
			}
			return
		}
		if first {
			c.SetReadDeadline(time.Time{})
		}
		switch req.Op {
		case "ping":
			closeAll(fds)
			helperapi.WriteResponse(c, helperapi.Response{Re: "ping", OK: true, Version: helperapi.Version, MinVersion: helperapi.MinVersion, UID: uid,
				Jailer: s.cfg.Jailer, Crypt: "dm-crypt (LUKS2, aes-xts-plain64)", Features: []string{helperapi.FeatureContainer}})
		case "start":
			if vm != nil || req.Start == nil {
				closeAll(fds)
				helperapi.WriteResponse(c, helperapi.Response{Re: "start", Code: helperapi.CodeBadRequest, Error: "one start per connection"})
				return
			}
			sess, resp, out, err := s.start(c, uid, req.Start, fds)
			if err != nil {
				s.log.Warn("VM start failed", "uid", uid, "name", req.Start.Name, "err", err)
				helperapi.WriteResponse(c, errResp("start", err))
				return
			}
			vm = sess
			resp.Re, resp.OK = "start", true
			werr := helperapi.WriteResponse(c, resp, out...)
			closeAll(out)
			if werr != nil {
				return
			}
		case "attach":
			if vm == nil || req.Attach == nil || len(fds) != 1 {
				closeAll(fds)
				helperapi.WriteResponse(c, helperapi.Response{Re: "attach", Code: helperapi.CodeBadRequest, Error: "attach needs a started VM, a volume and its image fd"})
				continue
			}
			f := os.NewFile(uintptr(fds[0]), "volume")
			resp, err := vm.attach(f, req.Attach)
			f.Close()
			req.Attach.Key = nil
			if err != nil {
				s.log.Warn("volume attach failed", "uid", uid, "vm", vm.id, "err", err)
				helperapi.WriteResponse(c, errResp("attach", err))
				continue
			}
			resp.Re, resp.OK = "attach", true
			helperapi.WriteResponse(c, resp)
		case "snapshot-base":
			closeAll(fds)
			if req.Snapshot == nil {
				helperapi.WriteResponse(c, helperapi.Response{Re: req.Op, Code: helperapi.CodeBadRequest, Error: "snapshot-base needs the VM's jail ID"})
				continue
			}
			s.mu.Lock()
			target := s.sessions[req.Snapshot.Of]
			s.baseSeq++
			id := fmt.Sprintf("%sbase%d", s.prefix(), s.baseSeq)
			s.mu.Unlock()
			if target == nil || target.uid != uid || target == vm {
				helperapi.WriteResponse(c, helperapi.Response{Re: req.Op, Code: helperapi.CodeBadRequest, Error: "no such VM of this uid"})
				continue
			}
			b, tm, err := target.snapshotBase(filepath.Join(s.cfg.StateDir, "snapshots", id))
			if err != nil {
				s.log.Warn("base snapshot failed", "uid", uid, "vm", req.Snapshot.Of, "err", err)
				helperapi.WriteResponse(c, errResp(req.Op, err))
				continue
			}
			b.id, b.uid, b.owner = id, uid, c
			s.mu.Lock()
			s.bases[id] = b
			s.mu.Unlock()
			fi, _ := os.Stat(b.mem)
			s.log.Info("base snapshot created", "base", id, "from", req.Snapshot.Of, "mem_bytes", fi.Size(), "timings", tm)
			helperapi.WriteResponse(c, helperapi.Response{Re: req.Op, OK: true, BaseID: id, BaseBytes: fi.Size(),
				BaseFiles: []string{b.state, b.mem, b.config}, Timings: tm})
		case "kill":
			closeAll(fds)
			if vm != nil {
				vm.stop()
			}
			helperapi.WriteResponse(c, helperapi.Response{Re: "kill", OK: true})
		case "memdump":
			closeAll(fds)
			if vm == nil {
				helperapi.WriteResponse(c, helperapi.Response{Re: "memdump", Code: helperapi.CodeBadRequest, Error: "no VM"})
				continue
			}
			fd, err := vm.memdump()
			if err != nil {
				helperapi.WriteResponse(c, errResp("memdump", err))
				continue
			}
			helperapi.WriteResponse(c, helperapi.Response{Re: "memdump", OK: true}, fd)
			unix.Close(fd)
		case "cpu":
			closeAll(fds)
			if vm == nil {
				helperapi.WriteResponse(c, helperapi.Response{Re: "cpu", Code: helperapi.CodeBadRequest, Error: "no VM"})
				continue
			}
			cpuMax, err := vm.lowerCPU(req.CPUQuotaUS)
			if err != nil {
				helperapi.WriteResponse(c, errResp("cpu", err))
				continue
			}
			helperapi.WriteResponse(c, helperapi.Response{Re: "cpu", OK: true, Jail: &helperapi.Jail{CPUMax: cpuMax}})
		default:
			closeAll(fds)
			helperapi.WriteResponse(c, helperapi.Response{Re: req.Op, Code: helperapi.CodeBadRequest, Error: "unknown op " + req.Op})
		}
	}
}

func (s *Server) allocSlot() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := 0; i < s.cfg.MaxVMs; i++ {
		if !s.slots[i] {
			s.slots[i] = true
			return i, nil
		}
	}
	return -1, herr(helperapi.CodeCapacity, "all %d VM slots are in use", s.cfg.MaxVMs)
}

func (s *Server) freeSlot(n int) {
	s.mu.Lock()
	delete(s.slots, n)
	s.mu.Unlock()
}

// ---- cgroups ----

// setupCgroup returns the parent cgroup for VMs (relative to the cgroup2
// mount). Under systemd with Delegate=, the helper moves itself into a
// leaf ("helper") of its own service cgroup so that the per-VM cgroups can
// live in a sibling ("vms") with cpu and memory enabled.
func (s *Server) setupCgroup() (string, error) {
	if s.cfg.CgroupParent != "" {
		return s.cfg.CgroupParent, nil
	}
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "", err
	}
	self := ""
	for _, ln := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.HasPrefix(ln, "0::") {
			self = strings.TrimPrefix(ln, "0::")
		}
	}
	if os.Getenv("INVOCATION_ID") != "" && strings.HasSuffix(self, ".service") {
		base := filepath.Join("/sys/fs/cgroup", self)
		if err := os.MkdirAll(filepath.Join(base, "helper"), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(base, "helper", "cgroup.procs"), []byte(fmt.Sprint(os.Getpid())), 0o644); err != nil {
			return "", fmt.Errorf("move into %s/helper: %w (is Delegate=yes set?)", base, err)
		}
		if err := os.WriteFile(filepath.Join(base, "cgroup.subtree_control"), []byte("+cpu +memory"), 0o644); err != nil {
			return "", fmt.Errorf("enable cpu, memory in %s: %w", base, err)
		}
		// pids for container VMMs (ADR-032 D5), where delegated.
		os.WriteFile(filepath.Join(base, "cgroup.subtree_control"), []byte("+pids"), 0o644)
		if err := os.MkdirAll(filepath.Join(base, "vms"), 0o755); err != nil {
			return "", err
		}
		return strings.TrimPrefix(self, "/") + "/vms", nil
	}
	return "tw-vm" + s.cfg.Instance, nil
}

// ---- stale state from a previous run ----

func (s *Server) cleanupStale() {
	p := s.prefix()
	// Mounts under our jails, deepest first.
	if b, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		var mps []string
		for _, ln := range strings.Split(string(b), "\n") {
			f := strings.Fields(ln)
			if len(f) > 4 && strings.HasPrefix(f[4], filepath.Join(s.cfg.JailBase, "firecracker", p)) {
				mps = append(mps, f[4])
			}
		}
		slices.SortFunc(mps, func(a, b string) int { return len(b) - len(a) })
		for _, m := range mps {
			unix.Unmount(m, unix.MNT_DETACH)
		}
	}
	// VMMs left in our cgroups.
	cgdir := filepath.Join("/sys/fs/cgroup", s.cgroup)
	if ents, err := os.ReadDir(cgdir); err == nil {
		for _, e := range ents {
			if e.IsDir() && strings.HasPrefix(e.Name(), p) {
				os.WriteFile(filepath.Join(cgdir, e.Name(), "cgroup.kill"), []byte("1"), 0o644)
				for i := 0; i < 50; i++ {
					if os.Remove(filepath.Join(cgdir, e.Name())) == nil {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
		}
	}
	// Volumes, then their loop devices.
	if ents, err := os.ReadDir("/sys/block"); err == nil {
		for _, e := range ents {
			nb, err := os.ReadFile(filepath.Join("/sys/block", e.Name(), "dm", "name"))
			if err != nil || !strings.HasPrefix(strings.TrimSpace(string(nb)), p) {
				continue
			}
			slaves, _ := os.ReadDir(filepath.Join("/sys/block", e.Name(), "slaves"))
			exec.Command("cryptsetup", "close", strings.TrimSpace(string(nb))).Run()
			for _, sl := range slaves {
				if strings.HasPrefix(sl.Name(), "loop") {
					exec.Command("losetup", "-d", "/dev/"+sl.Name()).Run()
				}
			}
		}
	}
	os.RemoveAll(filepath.Join(s.cfg.StateDir, "snapshots")) // bases die with their owners
	if ents, err := os.ReadDir("/run/netns"); err == nil {
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), p) {
				teardownNetns(e.Name())
			}
		}
	}
	if ents, err := os.ReadDir(filepath.Join(s.cfg.JailBase, "firecracker")); err == nil {
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), p) {
				os.RemoveAll(filepath.Join(s.cfg.JailBase, "firecracker", e.Name()))
			}
		}
	}
}

// ---- container guests ----

// makeScratch creates a sparse ext4 of sizeMiB at p (no journal: it is
// thrown away with the VM), owned by the jail uid.
func makeScratch(p string, sizeMiB, uid int) error {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = f.Truncate(int64(sizeMiB) << 20)
	if err == nil {
		err = f.Chown(uid, uid) // the open file, never the path
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	_, err = runStdin(nil, "mkfs.ext4", "-q", "-F", "-O", "^has_journal", "-E", "lazy_itable_init=1,nodiscard", "-m", "0", "-L", "tw-scratch", p)
	return err
}

// pidsController reports whether the VM cgroups can take pids.max.
func (s *Server) pidsController() bool {
	b, err := os.ReadFile("/sys/fs/cgroup/cgroup.controllers")
	return err == nil && slices.Contains(strings.Fields(string(b)), "pids")
}

// ---- small utilities ----

// freeHugePages2M: available 2 MiB pages, free minus reserved (a running
// VM's guest RAM is reserved at mmap and counted as used only once touched).
func freeHugePages2M() int {
	read := func(name string) int {
		b, err := os.ReadFile("/sys/kernel/mm/hugepages/hugepages-2048kB/" + name)
		if err != nil {
			return 0
		}
		var n int
		fmt.Sscan(strings.TrimSpace(string(b)), &n)
		return n
	}
	return max(0, read("free_hugepages")-read("resv_hugepages"))
}

func runStdin(stdin []byte, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != nil {
		pr, pw, err := os.Pipe()
		if err != nil {
			return "", err
		}
		cmd.Stdin = pr
		go func() {
			pw.Write(stdin)
			pw.Close()
		}()
		defer pr.Close()
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func writeJSONFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// copyFile copies the whole regular file src into dst (new, mode 0600,
// owned by uid/gid).
func copyFile(src *os.File, dst string, uid, gid int) error {
	st, err := src.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.NewSectionReader(src, 0, st.Size()))
	if err == nil {
		err = out.Chown(uid, gid) // the open file, never the path
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}
