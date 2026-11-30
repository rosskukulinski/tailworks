//go:build e2edocluster

package docluster

import (
	"testing"
	"time"
)

// TestFailedCommit is item 3: with the bucket refusing the object's log
// uploads (503 from the fault proxy; leases and reads still pass, so the
// node is not fenced), a write errors rather than answering, the next
// read shows the state from before it, and once the bucket takes writes
// again the object recovers and takes new writes.
func TestFailedCommit(t *testing.T) {
	rf := startRustFS(t)
	rf.bucket(t, "commit")
	c := newCluster(t, rf, "commit", divisor())
	a := c.start("a", "")

	a.mustCall(t, "o", "put", "k", "state", "v", "before")

	a.proxy.setRule(logWrites(fail))
	r, err := a.call("o", "put", "k", "state", "v", "failed")
	t.Logf("write while log uploads fail: status %d after %s: %s (err %v)", r.Status, r.Elapsed.Round(time.Millisecond), r.Raw, err)
	if err == nil && r.Status == 200 {
		t.Fatalf("a write whose log upload failed was acked: %s", r.Raw)
	}
	if n := a.proxy.faulted.Load(); n == 0 {
		t.Fatal("the proxy failed no upload: the write never reached the bucket")
	}

	// The output gate broke: the next request gets a fresh actor, which
	// must not serve the unconfirmed write.
	g, err := a.call("o", "get", "k", "state")
	t.Logf("read while log uploads still fail: status %d after %s: %s (err %v)", g.Status, g.Elapsed.Round(time.Millisecond), g.Raw, err)
	if err == nil && g.Status == 200 && g.Body["v"] != "before" {
		t.Fatalf("read after the failed commit = %v, want before (or an error)", g.Body["v"])
	}

	a.proxy.setRule(nil)
	healed := time.Now()
	g, _ = a.eventually(t, 30*time.Second, "o", "get", "k", "state")
	t.Logf("first read after the bucket heals (%s): %v", time.Since(healed).Round(time.Millisecond), g.Body["v"])
	// "Failed" means "may have run": an eviction can upload the captured
	// frames later, so either value is allowed once the bucket is back.
	if v := g.Body["v"]; v != "before" && v != "failed" {
		t.Fatalf("after recovery state = %v, want before or failed", v)
	}
	a.mustCall(t, "o", "put", "k", "state", "v", "after")
	if v := a.mustCall(t, "o", "get", "k", "state").Body["v"]; v != "after" {
		t.Fatalf("write after recovery not visible: %v", v)
	}
	if a.exited() {
		t.Fatalf("instance exited during a log-only fault: %v", a.exitErr)
	}

	// The same failure, but the bucket heals before the next request: the
	// failed commit's frames are still captured and may be uploaded
	// late, so the write may surface although its caller saw an error.
	a.mustCall(t, "o2", "put", "k", "state", "v", "before")
	a.proxy.setRule(logWrites(fail))
	if r, err := a.call("o2", "put", "k", "state", "v", "failed"); err == nil && r.Status == 200 {
		t.Fatalf("o2: a write whose log upload failed was acked: %s", r.Raw)
	}
	a.proxy.setRule(nil)
	g, _ = a.eventually(t, 30*time.Second, "o2", "get", "k", "state")
	t.Logf("o2, bucket healed before the next read: state %v (\"failed\" means the errored write became durable late)", g.Body["v"])
	if v := g.Body["v"]; v != "before" && v != "failed" {
		t.Fatalf("o2 after recovery state = %v, want before or failed", v)
	}

	// The recovered state is the bucket's: a fresh instance after a kill
	// serves the write made after recovery.
	a.kill()
	b := c.start("b", "")
	if r, _ := b.eventually(t, 60*time.Second, "o", "get", "k", "state"); r.Body["v"] != "after" {
		t.Fatalf("fresh instance after recovery: %v, want after", r.Body["v"])
	}
}
