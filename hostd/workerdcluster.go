package hostd

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rosskukulinski/tailworks/internal/workerdcaps"
)

// The patched workerd for replicated DO storage (ADR-patched-workerd,
// #696, #697, docs/design/upstream/).
//
// Releases ship bin/workerd-cluster next to bin/workerd: the pinned
// workerd tag with two patches that add opt-in ClusterConfig options.
// hostd runs it only for the workloads it puts in cluster mode
// (docluster.go); every other workload, and every cluster workload on a
// host without it, runs the stock workerd exactly as before. Which
// options it sets follows what the binary has (internal/workerdcaps), so
// a dev machine or CI with the npm workerd keeps today's behaviour, and a
// patched workerd given as -workerd (TW_WORKERD) works too.
//
//   - degradeOnLeaseLoss (#696): when the bucket stops answering, workerd
//     stops its Durable Objects and keeps serving the rest instead of
//     exiting. hostd notices (watchDegrade), reports the workload's DO
//     storage bucket_unreachable, waits for the bucket, then restarts
//     workerd so that it rejoins.
//   - a stable node id (#697): each instance keeps one id across its crash
//     restarts (WORKERD_CLUSTER_NODE_ID), so a restarted workerd takes its
//     dead predecessor's place at once instead of waiting out its lease.
//     workerd's contract is that a process starts under an id only once
//     the last one under it exited: hostd restarts a workerd only after
//     reaping its process group (restart.go), and a new hostd reaps what a
//     previous one left before starting anything (childreap.go). A blue/
//     green deploy runs two instances at once, so the new one gets a new
//     id (claimClusterNodeID).

// clusterWorkerdName is the patched workerd's file name, next to the
// stock one in a release's bin/.
const clusterWorkerdName = "workerd-cluster"

// clusterWorkerd is the workerd a replicated workload runs and what it
// supports.
type clusterWorkerd struct {
	path string
	caps workerdcaps.Caps
}

var clusterWorkerds sync.Map // stock path + stat -> clusterWorkerd

// clusterWorkerd picks the binary for a replicated workload: the stock
// workerd if it has the changes itself, else a bin/workerd-cluster next to
// it that has them and is the same workerd version, else the stock one
// without them. Cached per stock binary.
func (h *Host) clusterWorkerd() clusterWorkerd {
	stock := h.cfg.WorkerdBin
	st, err := os.Stat(stock)
	if err != nil {
		return clusterWorkerd{path: stock}
	}
	k := fmt.Sprintf("%s|%d|%d", stock, st.Size(), st.ModTime().UnixNano())
	if v, ok := clusterWorkerds.Load(k); ok {
		return v.(clusterWorkerd)
	}
	cw := h.pickClusterWorkerd(stock)
	clusterWorkerds.Store(k, cw)
	return cw
}

func (h *Host) pickClusterWorkerd(stock string) clusterWorkerd {
	if c, err := workerdcaps.Probe(stock); err == nil && c.All() {
		h.log.Info("DO cluster: the workerd has the cluster patches", "workerd", stock, "changes", c.String())
		return clusterWorkerd{path: stock, caps: c}
	}
	// The release layout: bin/workerd-cluster next to bin/workerd, through
	// a symlink too (npm's .bin, Homebrew).
	dirs := []string{filepath.Dir(stock)}
	if real, err := filepath.EvalSymlinks(stock); err == nil && filepath.Dir(real) != dirs[0] {
		dirs = append(dirs, filepath.Dir(real))
	}
	for _, d := range dirs {
		p := filepath.Join(d, clusterWorkerdName)
		if _, err := os.Stat(p); err != nil {
			continue
		}
		c, err := workerdcaps.Probe(p)
		if err != nil || !c.All() {
			h.log.Warn("DO cluster: "+clusterWorkerdName+" lacks the cluster patches; replicated workloads run the stock workerd, as before (docs/do-replication.md#bucket-outages-and-crashes)",
				"path", p, "changes", c.String(), "err", err)
			continue
		}
		want, err1 := workerdVersion(stock)
		got, err2 := workerdVersion(p)
		if err := errors.Join(err1, err2); err != nil || got != want {
			h.log.Warn("DO cluster: "+clusterWorkerdName+" is not the stock workerd's version; replicated workloads run the stock workerd, as before (docs/do-replication.md#bucket-outages-and-crashes)",
				"path", p, "version", got, "want", want, "err", err)
			continue
		}
		h.log.Info("DO cluster: replicated workloads run the patched workerd", "path", p, "version", got, "changes", c.String())
		return clusterWorkerd{path: p, caps: c}
	}
	return clusterWorkerd{path: stock}
}

// workerdVersion is `workerd --version`'s output ("workerd 2026-12-17").
func workerdVersion(bin string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	return strings.TrimSpace(string(out)), err
}

// clusterPatch is what an instance of a replicated workload does with the
// patched workerd's options (nil-safe: nil is the stock behaviour).
type clusterPatch struct {
	bin  string
	caps workerdcaps.Caps
	// nodeID is WORKERD_CLUSTER_NODE_ID ("" without caps.NodeID): the same
	// for every restart of this instance.
	nodeID string

	watch sync.Once
	// restart is set while hostd restarts a degraded workerd, so its exit
	// counts as neither a crash nor a bucket outage (restart.go).
	restart sync.Mutex
	planned bool
	// logSeen is how far into workerd.log degrade lines were handled.
	logSeen int64
}

// setupClusterPatch decides the binary and options for an instance about
// to run in cluster mode, and sets cl's. dir is the workload's directory
// (the DO storage's parent), where the node id is kept.
func (h *Host) setupClusterPatch(python bool, dir string, degrade *bool) (*clusterPatch, error) {
	cw := h.clusterWorkerd()
	if cw.path != h.cfg.WorkerdBin && python {
		// Pyodide's snapshots are made by, and keyed to, the stock workerd
		// (pysnapshot.go); a Python Worker keeps it, with its known limits.
		cw = clusterWorkerd{path: h.cfg.WorkerdBin}
		if c, err := workerdcaps.Probe(cw.path); err == nil {
			cw.caps = c
		}
	}
	cp := &clusterPatch{bin: cw.path, caps: cw.caps}
	*degrade = cw.caps.Degrade
	if cw.caps.NodeID {
		id, err := claimClusterNodeID(dir)
		if err != nil {
			return nil, fmt.Errorf("DO cluster node id: %w", err)
		}
		cp.nodeID = id
	}
	return cp, nil
}

// close releases the instance's node id once its workerd is gone.
func (cp *clusterPatch) close() {
	if cp != nil && cp.nodeID != "" {
		releaseClusterNodeID(cp.nodeID)
	}
}

// env is what workerd's environment gains.
func (cp *clusterPatch) env() []string {
	if cp == nil || cp.nodeID == "" {
		return nil
	}
	return []string{workerdcaps.NodeIDEnv + "=" + cp.nodeID}
}

// Node ids (#697). One file per workload, next to its DO storage: the id
// of the instance that started last. A new instance takes it unless a
// live instance of this hostd uses it (blue/green), and then writes a new
// one. An instance keeps its id for all its restarts.
const clusterNodeIDFile = "cluster-node-id"

var (
	clusterIDsMu   sync.Mutex
	clusterIDsLive = map[string]bool{}
)

var nodeIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

func claimClusterNodeID(dir string) (string, error) {
	clusterIDsMu.Lock()
	defer clusterIDsMu.Unlock()
	p := filepath.Join(dir, clusterNodeIDFile)
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	id := strings.TrimSpace(string(b))
	if !nodeIDRe.MatchString(id) || clusterIDsLive[id] {
		var r [16]byte
		rand.Read(r[:])
		id = hex.EncodeToString(r[:])
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
		tmp := p + ".tmp"
		if err := os.WriteFile(tmp, []byte(id+"\n"), 0o600); err != nil {
			return "", err
		}
		if err := os.Rename(tmp, p); err != nil {
			return "", err
		}
	}
	clusterIDsLive[id] = true
	return id, nil
}

func releaseClusterNodeID(id string) {
	clusterIDsMu.Lock()
	defer clusterIDsMu.Unlock()
	delete(clusterIDsLive, id)
}

// Degrade (#696).
const (
	// degradePollEvery paces the check for a degraded workerd.
	degradePollEvery = time.Second
	// degradeLogTail is how much of workerd.log the check reads.
	degradeLogTail = 64 << 10
)

// degradeMark is in the line a patched workerd logs once it left the
// cluster and stayed up (ClusterNode::degrade).
const degradeMark = "serving on without Durable Objects"

// startDegradeWatch starts watchDegrade once per instance, when its
// workerd has degradeOnLeaseLoss.
func (inst *instance) startDegradeWatch() {
	dc := inst.doc
	if dc == nil || dc.patch == nil || !dc.patch.caps.Degrade {
		return
	}
	dc.patch.watch.Do(func() {
		go inst.h.guard(roleSupervisor, inst.w.tenantID, inst.w.name, inst.watchDegrade) // panicguard.go
	})
}

// watchDegrade runs for the instance's life. A degraded workerd answers
// 503 on its cluster port's /ready and has logged why: hostd then reports
// the workload's DO storage bucket_unreachable (its stateless Worker
// keeps serving), waits until the bucket answers, and restarts workerd,
// which rejoins the cluster.
func (inst *instance) watchDegrade() {
	dc := inst.doc
	client := &http.Client{Timeout: degradePollEvery}
	t := time.NewTicker(degradePollEvery)
	defer t.Stop()
	for {
		select {
		case <-t.C:
		case <-inst.h.ctx.Done():
			return
		}
		if inst.stopping.Load() {
			return
		}
		if !inst.ready.Load() {
			continue
		}
		inst.mu.Lock()
		port := dc.port
		inst.mu.Unlock()
		if port == 0 || clusterReady(client, port) {
			continue
		}
		why, ok := inst.degradeLine()
		if !ok {
			continue
		}
		inst.degraded(why)
	}
}

// clusterReady asks workerd's cluster port whether it serves (GET /ready).
func clusterReady(c *http.Client, port uint16) bool {
	r, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/ready", port))
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == http.StatusOK
}

// degradeLine is the newest degrade line in workerd.log that the instance
// has not handled ("leaving the cluster: …").
func (inst *instance) degradeLine() (string, bool) {
	cp := inst.doc.patch
	f, err := os.Open(filepath.Join(inst.dir, "workerd.log"))
	if err != nil {
		return "", false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", false
	}
	size := st.Size()
	if size < cp.logSeen { // rotated
		cp.logSeen = 0
	}
	from := max(cp.logSeen, size-degradeLogTail)
	b := make([]byte, size-from)
	if _, err := f.ReadAt(b, from); err != nil && !errors.Is(err, io.EOF) {
		return "", false
	}
	i := bytes.LastIndex(b, []byte(degradeMark))
	if i < 0 {
		return "", false
	}
	cp.logSeen = size
	line := b[:i]
	if j := bytes.LastIndexByte(line, '\n'); j >= 0 {
		line = line[j+1:]
	}
	why := clusterExitLine(string(line))
	if why == "" {
		why = "workerd left the cluster"
	}
	return strings.TrimSuffix(strings.TrimSpace(why), ";"), true
}

// degraded handles a workerd that left the cluster and stayed up.
func (inst *instance) degraded(why string) {
	dc := inst.doc
	inst.mu.Lock()
	degraded := inst.cmd
	inst.mu.Unlock()
	inst.w.setDOReplication(DOBucketUnreachable, why+"; the stateless Worker keeps serving, Durable Objects fail until the bucket answers and workerd restarts")
	inst.h.log.Error("DO storage bucket unreachable: workerd left the cluster and serves without Durable Objects; restarting it once the bucket answers",
		"workload", inst.w.name, "why", why)
	for {
		ctx, cancel := context.WithTimeout(inst.h.ctx, doProbeTimeout)
		err := dc.proxy.Probe(ctx)
		cancel()
		if err == nil {
			break
		}
		select {
		case <-time.After(doProbeEvery):
		case <-inst.h.ctx.Done():
			return
		}
		if inst.stopping.Load() {
			return
		}
	}
	inst.mu.Lock()
	cmd, ex := inst.cmd, inst.exited
	inst.mu.Unlock()
	if cmd == nil || cmd.Process == nil || cmd != degraded || inst.stopping.Load() {
		return // stopped, or it exited meanwhile and restart.go restarted it
	}
	inst.h.log.Info("DO storage bucket answers again; restarting the degraded workerd", "workload", inst.w.name)
	cp := dc.patch
	cp.restart.Lock()
	cp.planned = true
	cp.restart.Unlock()
	cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-ex:
	case <-time.After(doStopKill):
		cmd.Process.Kill()
	case <-inst.h.ctx.Done():
	}
}

// doClusterPlanned reports whether the workerd that just exited was
// restarted by hostd after a degrade (watchDegrade), and with take clears
// it.
func (inst *instance) doClusterPlanned(take bool) bool {
	if inst.doc == nil || inst.doc.patch == nil {
		return false
	}
	cp := inst.doc.patch
	cp.restart.Lock()
	defer cp.restart.Unlock()
	p := cp.planned
	if take {
		cp.planned = false
	}
	return p
}

// workerdBin is the binary the instance's workerd runs.
func (inst *instance) workerdBin() string {
	if inst.doc != nil && inst.doc.patch != nil && inst.doc.patch.bin != "" {
		return inst.doc.patch.bin
	}
	return inst.h.cfg.WorkerdBin
}

// workerdEnv is the instance's workerd environment (workerdenv.go, plus
// its node id).
func (inst *instance) workerdEnv() []string {
	env := WorkerdEnv()
	if inst.doc != nil {
		env = append(env, inst.doc.patch.env()...)
	}
	return env
}
