//go:build e2edocluster

package docluster

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/internal/workerdcaps"
	"github.com/rosskukulinski/tailworks/netd/nettest"
)

// The tests here check the two changes that tailworks patches into the
// workerd it ships for cluster mode (ADR-patched-workerd,
// docs/design/upstream/). They run when the workerd under test has them,
// as the binary itself says (internal/workerdcaps), and skip against the
// stock npm workerd that dev and PR CI use. scripts/workerd-patched.sh
// builds the patched one:
//
//	TW_WORKERD=$(sh scripts/workerd-patched.sh --print-path) \
//	  go test -tags e2edocluster -count=1 -v -run TestUpstream ./e2e/docluster/

// upstreamChanges maps a change (workerdcaps.Caps.String's names) to its
// write-up.
var upstreamChanges = map[string]string{
	"degrade": "docs/design/upstream/workerd-degrade-on-lease-loss.md",
	"node-id": "docs/design/upstream/workerd-stable-node-id.md",
}

// workerdCaps is what the workerd the tests start directly has.
func workerdCaps(t *testing.T) workerdcaps.Caps {
	t.Helper()
	wd, err := nettest.WorkerdBinary()
	if err != nil {
		t.Fatal(err)
	}
	c, err := workerdcaps.Probe(wd)
	if err != nil {
		t.Fatalf("probing %s: %v", wd, err)
	}
	return c
}

// hostdCaps is what the workerd tw-hostd runs a replicated workload on
// has: -workerd's own, or a bin/workerd-cluster next to it
// (hostd/workerdcluster.go).
func (e *twEnv) hostdCaps() workerdcaps.Caps {
	if c, err := workerdcaps.Probe(e.workerd); err == nil && c.All() {
		return c
	}
	if c, err := workerdcaps.Probe(filepath.Join(filepath.Dir(e.workerd), "workerd-cluster")); err == nil && c.All() {
		return c
	}
	return workerdcaps.Caps{}
}

// upstreamNeeds skips t unless the workerd under test has change.
func upstreamNeeds(t *testing.T, change string) {
	t.Helper()
	c := workerdCaps(t)
	if change == "degrade" && c.Degrade || change == "node-id" && c.NodeID {
		return
	}
	t.Skipf("this workerd lacks %s (the stock npm workerd does): set TW_WORKERD to the patched one (scripts/workerd-patched.sh)", upstreamChanges[change])
}

// upstreamClusterOption adds opt (`name = value`) to the cluster section
// of c's config, which every instance c starts from then on reads.
func upstreamClusterOption(t *testing.T, c *cluster, opt string) {
	t.Helper()
	path := filepath.Join(c.dir, "config.capnp")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	found := false
	for i, l := range lines {
		if strings.HasPrefix(l, "  cluster = (") && strings.HasSuffix(l, "),") {
			lines[i] = strings.TrimSuffix(l, "),") + ", " + opt + "),"
			found = true
		}
	}
	if !found {
		t.Fatalf("no cluster section in %s", path)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestUpstreamBucketOutageDegrades is #696's "done when", against a
// workerd with degradeOnLeaseLoss: the bucket stops answering (docker
// pause), and where TestBucketOutage's instance exits, this one stays up.
// Its stateless route answers throughout, past the point where its lease
// has expired, and a request for a Durable Object fails fast once it left
// the cluster. Real timings (divisor 1), as TestBucketOutage measures.
// After the bucket is back, a restarted instance on the same disk serves
// every acked write.
func TestUpstreamBucketOutageDegrades(t *testing.T) {
	upstreamNeeds(t, "degrade")
	rf := startRustFS(t)
	rf.needContainer(t)
	rf.bucket(t, "degrade")
	c := newCluster(t, rf, "degrade", 1)
	upstreamClusterOption(t, c, "degradeOnLeaseLoss = true")
	a := c.start("a", "")
	for i := 0; i < 10; i++ {
		a.mustCall(t, "o", "put", "k", fmt.Sprintf("k%02d", i), "v", "1")
	}

	// Probe the stateless route every 100 ms. The bound is generous: what
	// counts is that it answers at all.
	type probe struct {
		at time.Time
		ok bool
	}
	var probes []probe
	stop := make(chan struct{})
	done := make(chan struct{})
	client := &http.Client{Timeout: 5 * time.Second}
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Millisecond):
			}
			p := probe{at: time.Now()}
			if r, err := client.Get("http://" + a.http + "/stateless"); err == nil {
				p.ok = r.StatusCode == 200
				r.Body.Close()
			}
			probes = append(probes, p)
		}
	}()

	rf.pause(t)
	paused := time.Now()
	t.Cleanup(func() { rf.unpause(t) })
	deadline := paused.Add(90 * time.Second)
	for !strings.Contains(a.log.String(), "leaving the cluster") {
		if a.exited() || time.Now().After(deadline) {
			close(stop)
			<-done
			t.Fatalf("no degrade within 90 s of the outage (exited %v: %v)\n%s", a.exited(), a.exitErr, tail(a.log.String(), 20))
		}
		time.Sleep(100 * time.Millisecond)
	}
	left := time.Since(paused)
	// Past the lease: peers may have taken the objects over by now.
	time.Sleep(25 * time.Second)

	// A Durable Object request fails, and fast: it claims nothing and
	// waits for no bucket. The bound is the behaviour under test (#696:
	// "DO requests fail fast").
	r, err := a.call("o", "get", "k", "k00")
	close(stop)
	<-done
	if err != nil || r.Status == 200 {
		t.Errorf("a DO request after the degrade: %v %d %s, want an error", err, r.Status, r.Raw)
	}
	if r.Elapsed > 2*time.Second {
		t.Errorf("a DO request after the degrade took %s, want it to fail fast", r.Elapsed)
	}
	if a.exited() {
		t.Fatalf("instance exited %s into the outage: %v\n%s", a.exitAt.Sub(paused), a.exitErr, tail(a.log.String(), 20))
	}
	var after, failed int
	for _, p := range probes {
		if p.at.Before(paused) {
			continue
		}
		after++
		if !p.ok {
			failed++
		}
	}
	t.Logf("left the cluster %s into the outage; %d of %d stateless probes since the pause failed; DO request answered %d in %s",
		left.Round(time.Millisecond), failed, after, r.Status, r.Elapsed.Round(time.Millisecond))
	t.Logf("last log lines:\n%s", tail(a.log.String(), 6))
	if failed > 0 || after == 0 {
		t.Errorf("the stateless route failed %d of %d probes during the outage, want none", failed, after)
	}

	// Bucket back; a supervisor restarts the instance on the same disk.
	rf.unpause(t)
	a.kill()
	b := c.start("a2", a.data)
	got, waited := b.eventually(t, 90*time.Second, "o", "dump")
	kv, _ := got.Body["kv"].(map[string]any)
	t.Logf("restarted instance on the same disk served the object %s after start, %d keys", waited.Round(time.Millisecond), len(kv))
	if len(kv) != 10 {
		t.Fatalf("after the outage %d of 10 acked writes: %v", len(kv), kv)
	}
}

// TestUpstreamCrashRestartKeepsNodeID is #697 against a workerd with a
// stable cluster node id (WORKERD_CLUSTER_NODE_ID): an instance is killed
// (SIGKILL, as a crash) and restarted on the same disk under the same id,
// as hostd restarts a crashed workerd. The object answers without waiting
// out the dead process's 20 s lease (17.7 s measured without the change,
// TestHostdRedeployAndCrash), and an alarm the dead process indexed runs
// on the new one without any request to its object. Real timings (divisor
// 1): the bound on the wait is the behaviour under test.
func TestUpstreamCrashRestartKeepsNodeID(t *testing.T) {
	upstreamNeeds(t, "node-id")
	id := make([]byte, 16)
	rand.Read(id)
	t.Setenv("WORKERD_CLUSTER_NODE_ID", hex.EncodeToString(id))
	rf := startRustFS(t)
	rf.bucket(t, "nodeid")
	c := newCluster(t, rf, "nodeid", 1)
	a := c.start("a", "")
	for i := 0; i < 10; i++ {
		a.mustCall(t, "o", "put", "k", fmt.Sprintf("k%02d", i), "v", "1")
	}
	a.mustCall(t, "al", "put", "k", "x", "v", "1")
	a.mustCall(t, "al", "alarm", "ms", "3000")
	a.kill()
	<-a.done

	b := c.start("a2", a.data)
	got, waited := b.eventually(t, 60*time.Second, "o", "dump")
	kv, _ := got.Body["kv"].(map[string]any)
	t.Logf("restarted under the same node id: the object answered %s after start, %d keys", waited.Round(time.Millisecond), len(kv))
	if len(kv) != 10 {
		t.Fatalf("after the crash %d of 10 acked writes: %v", len(kv), kv)
	}
	if waited > 5*time.Second {
		t.Errorf("the object answered %s after the restart, want well within the 20 s lease", waited.Round(time.Millisecond))
	}

	// The alarm object, untouched since the kill: only the inherited alarm
	// opens it.
	deadline := time.Now().Add(60 * time.Second)
	opened := func() int {
		l := b.log.String()
		return strings.Count(l, "epoch 2 open") - strings.Count(l, "epoch 2 opens")
	}
	for opened() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("the restarted instance never opened the alarm's object:\n%s", tail(b.log.String(), 20))
		}
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(time.Second)
	r := b.mustCall(t, "al", "fired")
	fired, _ := r.Body["fired"].([]any)
	if len(fired) != 1 {
		t.Fatalf("alarm ran %d times, want once: %v\n%s", len(fired), fired, tail(b.log.String(), 30))
	}
	if run, _ := fired[0].(map[string]any); run["instance"] != "a2" {
		t.Fatalf("alarm ran on %v, want a2", run["instance"])
	}
}
