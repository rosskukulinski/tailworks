//go:build e2edocluster

package docluster

import (
	"fmt"
	"testing"
	"time"
)

// TestAckIsDurable is item 2: every write that got its response survives
// kill -9 of the instance, and a fresh instance on an empty disk serves it
// (after the dead instance's node lease, 20 s / divisor, runs out).
func TestAckIsDurable(t *testing.T) {
	rf := startRustFS(t)
	rf.bucket(t, "durable")
	c := newCluster(t, rf, "durable", divisor())

	a := c.start("a", "")
	const n = 40
	for i := 0; i < n; i++ {
		a.mustCall(t, "o1", "put", "k", fmt.Sprintf("k%03d", i), "v", fmt.Sprint(i))
	}
	a.mustCall(t, "o1", "fput", "k", "facet", "v", "f1")
	a.kill()
	killed := time.Now()

	b := c.start("b", "")
	r, waited := b.eventually(t, 60*time.Second, "o1", "dump")
	t.Logf("fresh instance b served o1 %s after the kill (%s of retries)", time.Since(killed).Round(time.Millisecond), waited.Round(time.Millisecond))
	if r.Instance != "b" {
		t.Fatalf("o1 served by %q, want b", r.Instance)
	}
	kv, _ := r.Body["kv"].(map[string]any)
	if len(kv) != n {
		t.Fatalf("b has %d of the %d acked writes: %v", len(kv), n, kv)
	}
	for i := 0; i < n; i++ {
		if kv[fmt.Sprintf("k%03d", i)] != fmt.Sprint(i) {
			t.Fatalf("k%03d = %v, want %d", i, kv[fmt.Sprintf("k%03d", i)], i)
		}
	}
	if f := b.mustCall(t, "o1", "fget", "k", "facet"); f.Body["v"] != "f1" {
		t.Fatalf("facet value after takeover = %v, want f1", f.Body["v"])
	}
}
