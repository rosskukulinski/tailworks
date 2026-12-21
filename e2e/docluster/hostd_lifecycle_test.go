//go:build e2edocluster

package docluster

import (
	"fmt"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestHostdRedeployAndCrash: a replicated workload on one host across what
// hostd does to its workerd.
//
//   - A redeploy (blue/green: the new workerd starts on the same DO
//     directory while the old one still runs, then the old one gets
//     SIGTERM): the object answers on the new deployment at once, with
//     every write.
//   - A crash (kill -9 of workerd): hostd restarts it. With the patched
//     workerd (ADR-patched-workerd) the restart keeps the instance's node
//     id (WORKERD_CLUSTER_NODE_ID), so the objects answer at once. With
//     the stock one each process gets a new random node id, so the
//     restarted workerd waits out the dead one's 20 s node lease:
//     measured, not asserted, as a known limit of the stock workerd
//     (docs/do-replication.md).
func TestHostdRedeployAndCrash(t *testing.T) {
	rf := startRustFS(t)
	rf.bucket(t, "hostd-lifecycle")
	e := newTwEnv(t, rf, "hostd-lifecycle")
	e.startHost("h1", false)
	bundle := e.kvBundle()
	d, st, b := e.deploy(bundle, "h1", false)
	if st != 202 {
		t.Fatalf("deploy: %d %s", st, b)
	}
	d = e.waitActive(d.DeploymentID, 90*time.Second)
	host := d.Endpoint.MagicDNS
	for i := 0; i < 5; i++ {
		k := fmt.Sprintf("a%d", i)
		waitFor(t, e, 30*time.Second, "put "+k, func() bool { return e.kvPut(host, "o", k, "1") == nil })
	}

	// Redeploy on the same host.
	d2, st, b := e.deploy(bundle, "h1", false)
	if st != 202 {
		t.Fatalf("redeploy: %d %s", st, b)
	}
	d2 = e.waitActive(d2.DeploymentID, 90*time.Second)
	kv, w := e.eventuallyDump(d2.Endpoint.MagicDNS, "o", 60*time.Second)
	t.Logf("redeploy: active %s after the deploy; the object answered %s later with %d keys", d2.Endpoint.Status, w.Round(time.Millisecond), len(kv))
	if len(kv) != 5 {
		t.Fatalf("after the redeploy: %v", kv)
	}
	if w > 5*time.Second {
		t.Fatalf("after the redeploy the object took %s: the old workerd didn't hand it off", w)
	}
	waitFor(t, e, 10*time.Second, "put after redeploy", func() bool { return e.kvPut(d2.Endpoint.MagicDNS, "o", "b0", "1") == nil })

	// kill -9 of workerd.
	pid := 0
	for _, wl := range e.hostStatus("h1").Workloads {
		if wl.Workload == "kv" {
			pid = wl.PID
		}
	}
	if pid == 0 {
		t.Fatal("no workerd pid in hostd's status")
	}
	syscall.Kill(pid, syscall.SIGKILL)
	killed := time.Now()
	waitFor(t, e, 30*time.Second, "hostd restarts workerd", func() bool {
		for _, wl := range e.hostStatus("h1").Workloads {
			if wl.Workload == "kv" && wl.PID != 0 && wl.PID != pid {
				return true
			}
		}
		return false
	})
	restarted := time.Since(killed)
	waitFor(t, e, 30*time.Second, "stateless route after the crash", func() bool { return e.stateless(d2.Endpoint.MagicDNS) })
	stateless := time.Since(killed)
	kv, _ = e.eventuallyDump(d2.Endpoint.MagicDNS, "o", 90*time.Second)
	object := time.Since(killed)
	t.Logf("crash: hostd restarted workerd %s after kill -9; the stateless route answered at %s, the object at %s with %d keys (the dead process's node lease is 20 s)",
		restarted.Round(time.Millisecond), stateless.Round(time.Millisecond), object.Round(time.Millisecond), len(kv))
	if len(kv) != 6 {
		t.Fatalf("after the crash: %v", kv)
	}
	// The bound is the behaviour under test: well within the dead process's
	// 20 s node lease, which a new node id would wait out (#697).
	if e.hostdCaps().NodeID && object > 10*time.Second {
		t.Errorf("with a stable node id the object answered %s after kill -9, want well within the 20 s node lease", object.Round(time.Millisecond))
	}
	if s, detail, _ := e.kvState("h1"); s != "replicated" {
		t.Fatalf("after a crash (not the bucket) the state is %q: %s", s, detail)
	}
}

// TestHostdPreClusterStaysLocal: a workload whose DO storage was written
// before the host had a bucket stays on local disk when the bucket is
// turned on (workerd would refuse the directory; tailworks doesn't import
// it yet), keeps its data, and says why in its status.
func TestHostdPreClusterStaysLocal(t *testing.T) {
	rf := startRustFS(t)
	rf.bucket(t, "hostd-precluster")
	e := newTwEnv(t, rf, "hostd-precluster")
	e.startHost("h1", true) // no bucket yet
	d, st, b := e.deploy(e.kvBundle(), "h1", false)
	if st != 202 {
		t.Fatalf("deploy: %d %s", st, b)
	}
	d = e.waitActive(d.DeploymentID, 90*time.Second)
	host := d.Endpoint.MagicDNS
	waitFor(t, e, 30*time.Second, "put", func() bool { return e.kvPut(host, "o", "before", "1") == nil })
	if s, _, _ := e.kvState("h1"); s != "" {
		t.Fatalf("without a bucket the state is %q", s)
	}
	if r := e.deployment(d.DeploymentID).DOReplication; r != nil {
		t.Fatalf("without a bucket mgmt shows %+v", r)
	}

	e.stopHost("h1")
	e.startHost("h1", false) // with the bucket now
	waitFor(t, e, 60*time.Second, "kv resumed on local disk", func() bool {
		s, _, st := e.kvState("h1")
		return s == "local" && st == "active"
	})
	_, detail, _ := e.kvState("h1")
	t.Logf("with the bucket turned on: local: %s", detail)
	if !strings.Contains(detail, "from before replication") {
		t.Fatalf("detail: %q", detail)
	}
	kv, _ := e.eventuallyDump(host, "o", 60*time.Second)
	if kv["before"] != "1" {
		t.Fatalf("the pre-bucket write is gone: %v", kv)
	}
	waitFor(t, e, 15*time.Second, "mgmt shows local", func() bool {
		r := e.deployment(d.DeploymentID).DOReplication
		return r != nil && r.State == "local"
	})
	keys, _, _ := rf.client("hostd-precluster").list("tw/", 0)
	if len(keys) != 0 {
		t.Fatalf("a local-disk workload wrote to the bucket: %v", keys)
	}
}
