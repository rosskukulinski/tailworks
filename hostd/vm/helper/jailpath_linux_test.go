//go:build linux

package helper

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Paths under a VM's chroot (#895, security ledger H-vmhelper-path-follow).
// The jail uid owns the chroot directory, so once Firecracker runs, what
// the helper finds at a name there may be the VMM's doing. These tests
// plant what a VMM could (a symlink, a directory, a FIFO, a hard link) and
// check that the helper's opens refuse it rather than follow it as root.
// They run without root: the jail uid is the test's own, so a symlink's
// target is the test's file too, and only not following it keeps it shut.

// okVMM answers every Firecracker API call with 204: memdump's pause,
// snapshot and resume succeed, and only the open of the memory file is
// under test.
type okVMM struct{}

func (okVMM) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 204, Body: http.NoBody, Request: r}, nil
}

// plant puts kind at p: a regular file, a symlink to target, a directory,
// a FIFO, or a hard link to target.
func plant(t testing.TB, p, kind, target string) {
	t.Helper()
	os.RemoveAll(p)
	var err error
	switch kind {
	case "file":
		err = os.WriteFile(p, []byte("guest memory"), 0o600)
	case "symlink":
		err = os.Symlink(target, p)
	case "dir":
		err = os.Mkdir(p, 0o700)
	case "fifo":
		err = unix.Mkfifo(p, 0o600)
	case "hardlink":
		err = os.Link(target, p)
	case "missing":
	default:
		t.Fatalf("plant: unknown kind %q", kind)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// TestMemdumpNoFollow: memdump opens chroot/mem, which the VMM wrote (so
// the jail uid owns it), as root. A symlink there is not followed: the open
// fails instead of returning the target, and the target is left as it was.
// A directory, a FIFO (which would block a plain open) and a second link to
// another file are refused too; the real memory file is handed back.
func TestMemdumpNoFollow(t *testing.T) {
	chroot := t.TempDir()
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("root-only bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	sess := &session{chroot: chroot, jailID: os.Getuid(), api: &http.Client{Transport: okVMM{}}}
	mem := filepath.Join(chroot, "mem")
	for _, kind := range []string{"symlink", "dir", "fifo", "hardlink"} {
		plant(t, mem, kind, secret)
		type result struct {
			fd  int
			err error
		}
		done := make(chan result, 1)
		go func() {
			fd, err := sess.memdump()
			done <- result{fd, err}
		}()
		select {
		case r := <-done:
			if r.err == nil {
				b := make([]byte, 64)
				n, _ := unix.Read(r.fd, b)
				unix.Close(r.fd)
				t.Fatalf("memdump opened the %s at chroot/mem and read %q", kind, b[:n])
			}
			t.Logf("%s: %v", kind, r.err)
		case <-time.After(5 * time.Second):
			t.Fatalf("memdump blocked on the %s at chroot/mem", kind)
		}
		if b, err := os.ReadFile(secret); err != nil || string(b) != "root-only bytes" {
			t.Fatalf("after the %s: the target is %q, %v; want it untouched", kind, b, err)
		}
	}
	plant(t, mem, "file", "")
	fd, err := sess.memdump()
	if err != nil {
		t.Fatalf("the memory file itself: %v", err)
	}
	defer unix.Close(fd)
	b := make([]byte, 64)
	n, _ := unix.Read(fd, b)
	if string(b[:n]) != "guest memory" {
		t.Fatalf("read %q from the memory file", b[:n])
	}
	if _, err := os.Lstat(mem); !os.IsNotExist(err) {
		t.Fatalf("chroot/mem after memdump: %v, want it removed", err)
	}
}

// TestDialJailSock: the helper talks to Firecracker through api.sock in
// the chroot. The socket is pinned and checked before the connect, so a
// symlink at the name is refused rather than connected to as root, and so
// is anything that is not a socket of the jail uid.
func TestDialJailSock(t *testing.T) {
	chroot := t.TempDir()
	elsewhere := filepath.Join(t.TempDir(), "other.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(chroot, "api.sock"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	other, err := net.ListenUnix("unix", &net.UnixAddr{Name: elsewhere, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	c, err := dialJailSock(ctx, chroot, "api.sock", os.Getuid())
	if err != nil {
		t.Fatalf("the VMM's own socket: %v", err)
	}
	c.Close()
	if err := os.Symlink(elsewhere, filepath.Join(chroot, "link.sock")); err != nil {
		t.Fatal(err)
	}
	if c, err := dialJailSock(ctx, chroot, "link.sock", os.Getuid()); err == nil {
		c.Close()
		t.Fatal("a symlink to another socket was connected to")
	}
	if err := os.WriteFile(filepath.Join(chroot, "file.sock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := dialJailSock(ctx, chroot, "file.sock", os.Getuid()); err == nil {
		c.Close()
		t.Fatal("a regular file was dialled")
	}
	if c, err := dialJailSock(ctx, chroot, "api.sock", os.Getuid()+1); err == nil {
		c.Close()
		t.Fatal("a socket of another uid was connected to")
	}
	if _, err := dialJailSock(ctx, chroot, "missing.sock", os.Getuid()); err == nil {
		t.Fatal("a missing socket was dialled")
	}
}

// TestChownJailNodeNoFollow: the volume's device node is made by the
// helper (Mknod, so root's) in the chroot and then given to the jail uid.
// The ownership change goes to the node the helper checks on an open fd,
// never to the path: a symlink or a regular file swapped in at the name,
// or a node of another device, is refused. Needs root (mknod).
func TestChownJailNodeNoFollow(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root (mknod)")
	}
	chroot := t.TempDir()
	rdev := unix.Mkdev(7, 0) // loop0; the device need not exist
	if err := unix.Mknod(filepath.Join(chroot, "vol"), unix.S_IFBLK|0o600, int(rdev)); err != nil {
		t.Fatal(err)
	}
	if err := chownJailNode(chroot, "vol", 12345, 12345, rdev); err != nil {
		t.Fatalf("the node itself: %v", err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(filepath.Join(chroot, "vol"), &st); err != nil || st.Uid != 12345 || st.Gid != 12345 {
		t.Fatalf("node owner after chown: %d:%d, %v", st.Uid, st.Gid, err)
	}
	if err := chownJailNode(chroot, "vol", 12345, 12345, rdev); err == nil {
		t.Fatal("a node already given away was accepted again")
	}
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("root's"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		kind, target string
		rdev         uint64
	}{
		{"symlink", victim, rdev},
		{"file", "", rdev},
		{"hardlink", victim, rdev},
	} {
		plant(t, filepath.Join(chroot, "vol"), c.kind, c.target)
		if err := chownJailNode(chroot, "vol", 12345, 12345, c.rdev); err == nil {
			t.Errorf("%s at the node's name: accepted", c.kind)
		}
	}
	os.Remove(filepath.Join(chroot, "vol"))
	if err := unix.Mknod(filepath.Join(chroot, "vol"), unix.S_IFBLK|0o600, int(unix.Mkdev(7, 1))); err != nil {
		t.Fatal(err)
	}
	if err := chownJailNode(chroot, "vol", 12345, 12345, rdev); err == nil {
		t.Error("a node of another device: accepted")
	}
	if err := unix.Lstat(victim, &st); err != nil || st.Uid != 0 {
		t.Fatalf("the victim file is owned by %d, %v; want root", st.Uid, err)
	}
}

// FuzzHelperPaths: whatever the VMM plants under its chroot, and whatever
// the name, openJailFile either fails or returns exactly the regular file
// at that one path component (the same inode lstat sees there), owned by
// the jail uid, with one link. It never resolves a name with a separator,
// an empty name, "." or "..".
func FuzzHelperPaths(f *testing.F) {
	for _, name := range []string{"mem", "snap", "../mem", "a/b", "", ".", "..", "/mem", "mem\x00x", strings.Repeat("n", 300)} {
		for _, kind := range []string{"file", "symlink", "dir", "fifo", "hardlink", "missing"} {
			f.Add(name, kind)
		}
	}
	kinds := []string{"file", "symlink", "dir", "fifo", "hardlink", "missing"}
	f.Fuzz(func(t *testing.T, name, kind string) {
		if !sliceHas(kinds, kind) {
			kind = kinds[len(kind)%len(kinds)]
		}
		chroot := t.TempDir()
		outside := filepath.Join(t.TempDir(), "outside")
		if err := os.WriteFile(outside, []byte("outside the jail"), 0o600); err != nil {
			t.Fatal(err)
		}
		// Plant only where a VMM could: a single component in its chroot.
		if name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00") {
			if err := plantErr(filepath.Join(chroot, name), kind, outside); err != nil {
				return // a name the filesystem refuses (too long, ...)
			}
		}
		fd, err := openJailFile(chroot, name, os.Getuid())
		if err != nil {
			return
		}
		defer unix.Close(fd)
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
			t.Fatalf("opened %q, which is not one path component", name)
		}
		var st, lst unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			t.Fatal(err)
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || int(st.Uid) != os.Getuid() {
			t.Fatalf("%s %q: opened mode %#o, %d links, uid %d", kind, name, st.Mode, st.Nlink, st.Uid)
		}
		if err := unix.Lstat(filepath.Join(chroot, name), &lst); err != nil || lst.Dev != st.Dev || lst.Ino != st.Ino {
			t.Fatalf("%s %q: the fd is not the entry at that name (%v)", kind, name, err)
		}
	})
}

func sliceHas(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// plantErr is plant for the fuzzer: it returns the error instead of
// failing the test (fuzzed names can be ones the filesystem refuses).
func plantErr(p, kind, target string) error {
	os.RemoveAll(p)
	switch kind {
	case "file":
		return os.WriteFile(p, []byte("guest memory"), 0o600)
	case "symlink":
		return os.Symlink(target, p)
	case "dir":
		return os.Mkdir(p, 0o700)
	case "fifo":
		return unix.Mkfifo(p, 0o600)
	case "hardlink":
		return os.Link(target, p)
	}
	return nil
}
