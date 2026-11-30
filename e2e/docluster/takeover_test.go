//go:build e2edocluster

package docluster

import (
	"strings"
	"testing"
	"time"
)

// TestAlarmAcrossTakeover is item 5 (alarms): an alarm set on one
// instance, which is then killed, runs on the instance that takes over,
// without any request to the object: a peer adopts a dead instance's
// alarms once its lease expires.
func TestAlarmAcrossTakeover(t *testing.T) {
	rf := startRustFS(t)
	rf.bucket(t, "alarm")
	c := newCluster(t, rf, "alarm", divisor())
	a := c.start("a", "")
	b := c.start("b", "")

	a.mustCall(t, "al", "put", "k", "x", "v", "1") // a owns it
	a.mustCall(t, "al", "alarm", "ms", "1500")
	a.kill()
	killed := time.Now()

	// Wait without touching the object: only alarm adoption can open it
	// on b (the bucket log shows alarms/<a's node>/… moved to b's).
	deadline := killed.Add(60 * time.Second)
	for !strings.Contains(b.log.String(), "epoch 2 open") {
		if time.Now().After(deadline) {
			t.Fatalf("b never opened the object for its alarm:\n%s", tail(b.log.String(), 20))
		}
		time.Sleep(100 * time.Millisecond)
	}
	opened := time.Since(killed)
	time.Sleep(time.Second)
	r := b.mustCall(t, "al", "fired")
	fired, _ := r.Body["fired"].([]any)
	t.Logf("b opened the object for its alarm %s after the kill; runs: %v", opened.Round(time.Millisecond), fired)
	if len(fired) != 1 {
		t.Fatalf("alarm ran %d times, want once: %v\n--- b log ---\n%s", len(fired), fired, tail(b.log.String(), 30))
	}
	run := fired[0].(map[string]any)
	if run["instance"] != "b" {
		t.Fatalf("alarm ran on %v, want b", run["instance"])
	}
	at := time.UnixMilli(int64(run["at"].(float64)))
	t.Logf("alarm was due %s after it was set; ran %s after the kill", 1500*time.Millisecond, at.Sub(killed).Round(time.Millisecond))
}

// TestFacetAcrossTakeover is item 5 (facets): the root actor and its facet
// are two databases (two lanes of one log); both move together, and the
// facet keeps taking writes on the new owner.
func TestFacetAcrossTakeover(t *testing.T) {
	rf := startRustFS(t)
	rf.bucket(t, "facet")
	c := newCluster(t, rf, "facet", divisor())
	a := c.start("a", "")
	a.mustCall(t, "fo", "put", "k", "root", "v", "r1")
	a.mustCall(t, "fo", "fput", "k", "f", "v", "f1")
	a.mustCall(t, "fo", "fput", "k", "f", "v", "f2")
	a.kill()

	b := c.start("b", "")
	if r, _ := b.eventually(t, 60*time.Second, "fo", "fget", "k", "f"); r.Body["v"] != "f2" || r.Instance != "b" {
		t.Fatalf("facet after takeover: %v on %s, want f2 on b", r.Body["v"], r.Instance)
	}
	if r := b.mustCall(t, "fo", "get", "k", "root"); r.Body["v"] != "r1" {
		t.Fatalf("root after takeover: %v, want r1", r.Body["v"])
	}
	b.mustCall(t, "fo", "fput", "k", "f", "v", "f3")
	b.kill()

	// A second takeover carries the write made on b.
	d := c.start("d", "")
	if r, _ := d.eventually(t, 60*time.Second, "fo", "fget", "k", "f"); r.Body["v"] != "f3" {
		t.Fatalf("facet after a second takeover: %v, want f3", r.Body["v"])
	}
	if !strings.Contains(d.log.String(), "2 databases") {
		t.Logf("note: d's restore log does not mention 2 databases:\n%s", tail(d.log.String(), 10))
	}
}

// TestRouting is item 6: two instances in one cluster. A request for an
// object reaches its owner whichever instance it comes in on; a clean
// stop (SIGTERM) hands the object to the peer at once rather than after
// the node lease. One cluster per workload is the shape the design note
// proposes; whether tailworks runs several replicas of one workload in it
// is a hostd question this suite does not answer.
func TestRouting(t *testing.T) {
	rf := startRustFS(t)
	rf.bucket(t, "route")
	c := newCluster(t, rf, "route", divisor())
	a := c.start("a", "")
	b := c.start("b", "")

	a.mustCall(t, "ro", "put", "k", "x", "v", "1")
	for i := 0; i < 5; i++ {
		r := b.mustCall(t, "ro", "whoami")
		if r.Body["instance"] != "a" {
			t.Fatalf("request via b ran on %v, want the owner a", r.Body["instance"])
		}
	}
	// A write through b lands in a's object.
	b.mustCall(t, "ro", "put", "k", "y", "v", "2")
	if r := a.mustCall(t, "ro", "get", "k", "y"); r.Body["v"] != "2" {
		t.Fatalf("write via b not visible on a: %v", r.Body["v"])
	}

	// An object first touched on b is b's.
	b.mustCall(t, "rb", "put", "k", "x", "v", "1")
	if r := a.mustCall(t, "rb", "whoami"); r.Body["instance"] != "b" {
		t.Fatalf("rb via a ran on %v, want b", r.Body["instance"])
	}

	// Clean stop of a: its object moves to b well inside the node lease.
	stop := time.Now()
	if err := a.term(15 * time.Second); err != nil {
		t.Fatal(err)
	}
	t.Logf("a exited %s after SIGTERM (%v)", time.Since(stop).Round(time.Millisecond), a.exitErr)
	r, waited := b.eventually(t, 30*time.Second, "ro", "dump")
	t.Logf("ro served by %s %s after a exited (lease would be %s)", r.Instance, waited.Round(time.Millisecond), 20*time.Second/time.Duration(divisor()))
	kv, _ := r.Body["kv"].(map[string]any)
	if r.Instance != "b" || kv["x"] != "1" || kv["y"] != "2" {
		t.Fatalf("after the handoff: %v on %s", kv, r.Instance)
	}
}

// TestPreClusterDataRefused: a data directory that already holds Durable
// Objects from a non-cluster workerd is refused at startup, not imported
// (workerd.capnp ClusterConfig). Existing tailworks DO data needs an
// importer before cluster mode can be turned on for it.
func TestPreClusterDataRefused(t *testing.T) {
	rf := startRustFS(t)
	rf.bucket(t, "precluster")
	plain := newCluster(t, rf, "precluster", 0)
	data := t.TempDir()
	p := plain.start("plain", data)
	p.mustCall(t, "old", "put", "k", "x", "v", "1")
	if err := p.term(10 * time.Second); err != nil {
		t.Fatal(err)
	}

	c := newCluster(t, rf, "precluster", divisor())
	in := c.spawn("cluster", data)
	select {
	case <-in.done:
	case <-time.After(30 * time.Second):
		t.Fatalf("cluster instance on a pre-cluster data dir is still running:\n%s", tail(in.log.String(), 20))
	}
	t.Logf("refused: %v\n%s", in.exitErr, tail(in.log.String(), 5))
	if in.exitErr == nil {
		t.Fatal("cluster instance on a pre-cluster data dir exited 0")
	}
}
