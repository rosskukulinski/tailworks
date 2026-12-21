package hostd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/dobucket"
	"github.com/rosskukulinski/tailworks/hostd/gen"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// Replicated Durable Object storage (ADR-056, #680,
// docs/do-replication.md): with tw-hostd -do-bucket, a process-tier
// workload's workerd runs in workerd's experimental cluster mode. Every
// DO commit is uploaded to the operator's bucket before its output is
// released, and an object restores from the bucket wherever it is claimed
// next: after a crash, a fence or a move to another host.
//
//   - Opt in, per host: no -do-bucket, no change (gen emits no cluster
//     section, no proxy runs, nothing is reported).
//   - Per workload: only one with Durable Objects (classes, D1/KV stores,
//     Workflows) whose DO directory holds nothing from before cluster
//     mode. workerd refuses such a directory, and tailworks doesn't import
//     it yet, so that workload stays on local disk and says why.
//   - The bucket's credentials stay in hostd: workerd reaches the bucket
//     through a per-instance loopback proxy (hostd/dobucket) that holds the
//     only credentials workerd has, re-signs with the bucket's, keeps the
//     workload inside <prefix>/<tenant>/<workload>/, and is closed when the
//     instance stops. The sandbox gains one loopback connect (the proxy)
//     and one loopback bind (the cluster address, which nothing else uses:
//     one member per workload per host at a time).
//   - Fencing (ADR-028) is two fences in series: mgmt's lease decides which
//     host runs the workload, the bucket's per-object ownership which
//     instance may ack. A self-fence or an undeploy stops workerd with
//     SIGTERM, which hands every object off at once (doStopWait gives it
//     the time), instead of leaving them to its 20 s node lease.
//   - A bucket outage: on the stock workerd it ends workerd (it leaves the
//     cluster rather than serve without its lease), stateless Worker
//     included (Gap 1 of the design note). hostd tells that exit from a
//     crash, reports the workload's DO storage as bucket_unreachable (tw
//     status, mgmt), and restarts workerd as soon as the bucket answers
//     again. On the patched workerd (workerdcluster.go,
//     ADR-patched-workerd) workerd stops only its Durable Objects; hostd
//     reports the same state and restarts it the same way.

// DO replication states (WorkloadStatus.DOReplication,
// mgmtapi.DOReplication).
const (
	// DOReplicated: the workload's objects are replicated to the bucket.
	DOReplicated = "replicated"
	// DOLocal: a bucket is configured, but this workload's DO storage
	// stays on this host's disk; Detail says why.
	DOLocal = "local"
	// DOBucketUnreachable: workerd left the cluster because the bucket
	// stopped answering; hostd restarts it once the bucket answers.
	DOBucketUnreachable = "bucket_unreachable"
)

// DOReplicationStatus is a workload's DO replication (nil without a
// bucket, or for a workload with no Durable Objects).
type DOReplicationStatus struct {
	State  string
	Detail string `json:",omitempty"`
	// Since is when the state began (Unix ms).
	Since int64 `json:",omitempty"`
}

// Timings.
const (
	// doStopTimeout is workerd's stopTimeoutMs for a cluster instance:
	// from SIGTERM, objects are handed off by 3/4 of it and the process
	// exits by about all of it. Short, because requests wait at the gate
	// while a deploy stops the old instance.
	doStopTimeout = 3 * time.Second
	// doStopKill is when stop() SIGKILLs a cluster instance that hasn't
	// exited (non-cluster instances: 3 s).
	doStopKill = doStopTimeout + 2*time.Second
	// doProbeEvery and doProbeTimeout pace the bucket probe after an exit
	// the bucket caused.
	doProbeEvery   = time.Second
	doProbeTimeout = 3 * time.Second
)

// doCluster is one instance's replicated DO storage.
type doCluster struct {
	proxy *dobucket.Proxy
	cfg   *gen.Cluster

	// port is the cluster address's port, picked at each start.
	port uint16

	// patch: the patched workerd's binary and options (workerdcluster.go).
	patch *clusterPatch
}

// doClusterSetup decides whether the instance about to start replicates its
// DO storage, and if so starts its proxy and sets o.Cluster. It records the
// decision on w (DOReplication). nil, nil: local disk.
func (h *Host) doClusterSetup(w *workload, app *bundle.App, tier string, o *gen.Options) (*doCluster, error) {
	b := h.cfg.DOBucket
	if b == nil {
		if dir := clusterMarked(o.DOStorage); dir != "" {
			h.log.Warn("DO storage was replicated to a bucket before (tw-hostd ran with -do-bucket); without it, this host's copy is served, which may lack objects that lived on other hosts. Writes made now won't reach the bucket",
				"workload", w.name, "dir", dir)
		}
		return nil, nil
	}
	if !gen.HasDurableObjects(app) {
		w.setDOReplication("", "")
		return nil, nil
	}
	if tier == bundle.TierMicroVM {
		w.setDOReplication(DOLocal, "the microVM tier keeps DO storage on its encrypted volume; replication to the bucket is not supported there yet")
		return nil, nil
	}
	if dir := preClusterObjects(o.DOStorage); dir != "" {
		why := fmt.Sprintf("%s holds Durable Objects from before replication was turned on; they stay on this host's disk (tailworks doesn't import them into the bucket yet). See docs/do-replication.md#known-limits", dir)
		h.log.Warn("DO storage not replicated", "workload", w.name, "why", why)
		w.setDOReplication(DOLocal, why)
		return nil, nil
	}
	scope, err := b.Scope(w.tenantID, w.name)
	if err != nil {
		return nil, err
	}
	px, err := dobucket.Listen(b, scope)
	if err != nil {
		return nil, fmt.Errorf("DO bucket proxy: %w", err)
	}
	var degrade bool
	patch, err := h.setupClusterPatch(app.Python, filepath.Dir(o.DOStorage), &degrade) // workerdcluster.go
	if err != nil {
		px.Close()
		return nil, err
	}
	var kb [32]byte
	rand.Read(kb[:])
	cr := px.Credentials()
	dc := &doCluster{proxy: px, cfg: &gen.Cluster{
		Bucket: px.Bucket(), Endpoint: px.Endpoint(), Region: px.Region(),
		AccessKeyID: cr.AccessKeyID, SecretAccessKey: cr.SecretAccessKey,
		Key:           hex.EncodeToString(kb[:]),
		StopTimeoutMs: int(doStopTimeout / time.Millisecond),
		TimeDivisor:   b.TimeDivisor,
		// The patched workerd's (workerdcluster.go).
		DegradeOnLeaseLoss: degrade,
	}, patch: patch}
	o.Cluster = dc.cfg
	if cur := w.doReplication(); cur == nil || cur.State != DOBucketUnreachable {
		w.setDOReplication(DOReplicated, b.URL(scope+"/"))
	}
	return dc, nil
}

// close stops the instance's bucket access (nil-safe).
func (dc *doCluster) close() {
	if dc != nil {
		dc.proxy.Close()
		dc.patch.close()
	}
}

// doClusterArgs adds the cluster address to workerd's command line (a free
// loopback port, picked at each start) and the two ports to its sandbox:
// bind the cluster address, connect to the proxy.
func (inst *instance) doClusterArgs(args []string, bind, connect []uint16) ([]string, []uint16, []uint16) {
	dc := inst.doc
	if dc == nil {
		return args, bind, connect
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err == nil {
		inst.mu.Lock()
		dc.port = uint16(ln.Addr().(*net.TCPAddr).Port)
		inst.mu.Unlock()
		ln.Close()
	} else {
		inst.h.log.Warn("DO cluster: no free loopback port", "err", err)
	}
	inst.mu.Lock()
	port := dc.port
	inst.mu.Unlock()
	inst.startDegradeWatch() // workerdcluster.go
	bind = append(append([]uint16(nil), bind...), port)
	connect = append(append([]uint16(nil), connect...), dc.proxy.Port())
	return append(args, "--verbose", "--cluster-addr", fmt.Sprintf("127.0.0.1:%d", port)), bind, connect
}

// doStopWait is how long stop() waits after SIGTERM before SIGKILL.
func (inst *instance) doStopWait() time.Duration {
	if inst.doc != nil {
		return doStopKill
	}
	return 3 * time.Second
}

// doClusterExit runs when a cluster instance's workerd exited on its own
// (restart.go), with d the restart backoff and tail its last log lines. An
// exit the bucket caused marks the workload bucket_unreachable and waits
// until the bucket answers a probe, then restarts at once; anything else
// keeps the usual backoff.
func (inst *instance) doClusterExit(d time.Duration, tail string) time.Duration {
	dc := inst.doc
	if dc == nil {
		return d
	}
	if inst.doClusterPlanned(true) { // workerdcluster.go: hostd restarted a degraded workerd
		return restartBase
	}
	lastOK, lastErr, errText := dc.proxy.Health()
	left := clusterExitLine(tail)
	if left == "" && !(lastErr.After(lastOK)) {
		return d // a crash, not the bucket
	}
	why := left
	if why == "" {
		why = "workerd exited after the bucket stopped answering: " + errText
	} else if errText != "" && lastErr.After(lastOK) {
		why += " (last bucket error: " + errText + ")"
	}
	// Reported at once (the workload is down now); a restarted workerd
	// that answers its health check reports it replicated again.
	prev := inst.w.doReplication()
	inst.w.setDOReplication(DOBucketUnreachable, why+"; the workload (its stateless Worker too) restarts once the bucket answers")
	ctx, cancel := context.WithTimeout(inst.h.ctx, doProbeTimeout)
	err := dc.proxy.Probe(ctx)
	cancel()
	if err == nil {
		inst.h.log.Warn("DO cluster: workerd left the cluster, but the bucket answers now; restarting", "workload", inst.w.name, "why", why)
		if prev != nil && prev.State != DOBucketUnreachable {
			inst.w.setDOReplication(prev.State, prev.Detail)
		}
		return d
	}
	inst.h.log.Error("DO storage bucket unreachable: workerd left the cluster; waiting for the bucket before restarting it", "workload", inst.w.name, "why", why, "probe", err)
	for !inst.stopping.Load() && inst.h.ctx.Err() == nil {
		select {
		case <-time.After(doProbeEvery):
		case <-inst.h.ctx.Done():
			return d
		}
		ctx, cancel := context.WithTimeout(inst.h.ctx, doProbeTimeout)
		err := dc.proxy.Probe(ctx)
		cancel()
		if err == nil {
			inst.h.log.Info("DO storage bucket answers again; restarting workerd", "workload", inst.w.name)
			return restartBase
		}
	}
	return d
}

// doClusterRecovered: a restarted cluster instance answered its health
// check, so it reached the bucket (workerd reads it at startup).
func (inst *instance) doClusterRecovered() {
	if inst.doc == nil {
		return
	}
	if cur := inst.w.doReplication(); cur != nil && cur.State == DOBucketUnreachable {
		inst.w.setDOReplication(DOReplicated, inst.h.cfg.DOBucket.URL(inst.doc.proxy.Scope()+"/"))
		inst.h.log.Info("DO storage bucket reachable again; workload serving", "workload", inst.w.name)
	}
}

// clusterExitLine is workerd's line saying why it left the cluster ("" if
// the log has none): "leaving the cluster: its lease cannot be kept:
// renewal timed out", or a startup failure to reach the bucket.
func clusterExitLine(tail string) string {
	lines := strings.Split(tail, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := lines[i]
		for _, m := range []string{"leaving the cluster: ", "cluster: "} {
			if j := strings.Index(l, m); j >= 0 {
				return strings.TrimSpace(l[j:])
			}
		}
	}
	return ""
}

func (w *workload) setDOReplication(state, detail string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if state == "" {
		w.doRepl = nil
		return
	}
	if w.doRepl != nil && w.doRepl.State == state && w.doRepl.Detail == detail {
		return
	}
	w.doRepl = &DOReplicationStatus{State: state, Detail: detail, Since: time.Now().UnixMilli()}
}

func (w *workload) doReplication() *DOReplicationStatus {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.doRepl == nil {
		return nil
	}
	c := *w.doRepl
	return &c
}

// doReplicationReportLocked is the heartbeat's view (w.mu held).
func (w *workload) doReplicationReportLocked() *mgmtapi.DOReplication {
	if w.doRepl == nil {
		return nil
	}
	return &mgmtapi.DOReplication{State: w.doRepl.State, Detail: w.doRepl.Detail}
}

// preClusterObjects returns the first namespace directory under dir that
// holds Durable Objects written without cluster mode ("" if none). It is
// workerd's own test (server/actor.rs claim_directory): a directory without
// a .cluster marker holding a database other than metadata.sqlite. workerd
// refuses such a directory at startup.
func preClusterObjects(dir string) string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		ns := filepath.Join(dir, e.Name())
		if _, err := os.Stat(filepath.Join(ns, ".cluster")); err == nil {
			continue
		}
		files, _ := os.ReadDir(ns)
		for _, f := range files {
			if n := f.Name(); strings.HasSuffix(n, ".sqlite") && n != "metadata.sqlite" {
				return ns
			}
		}
	}
	return ""
}

// clusterMarked returns a namespace directory under dir that cluster mode
// has claimed ("" if none).
func clusterMarked(dir string) string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range ents {
		if _, err := os.Stat(filepath.Join(dir, e.Name(), ".cluster")); err == nil {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}
