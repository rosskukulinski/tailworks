//go:build e2edocluster

package docluster

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// withStopTimeout sets the cluster section's stopTimeoutMs (hostd uses
// 3000: hostd/docluster.go doStopTimeout).
func (c *cluster) withStopTimeout(ms string) {
	p := filepath.Join(c.dir, "config.capnp")
	b, _ := os.ReadFile(p)
	os.WriteFile(p, []byte(strings.Replace(string(b), "unsafeTimeDivisor", "stopTimeoutMs = "+ms+", unsafeTimeDivisor", 1)), 0o644)
}

// TestStopHandsOffWithoutPeers: SIGTERM hands a lone instance's objects
// back to the bucket, so the next instance (another host after a fence,
// or the next deploy on this one) claims them at once instead of waiting
// out the 20 s node lease. hostd relies on it when it stops or fences a
// workload; it runs workerd with stopTimeoutMs 3000, which ends the
// handoff at 2.25 s.
func TestStopHandsOffWithoutPeers(t *testing.T) {
	rf := startRustFS(t)
	rf.bucket(t, "lone")
	for _, ms := range []string{"8000", "3000"} {
		t.Run("stopTimeoutMs="+ms, func(t *testing.T) {
			c := newCluster(t, rf, "lone", 1)
			c.withStopTimeout(ms)
			a := c.start("a", "")
			a.mustCall(t, "o", "put", "k", "x", "v", "1")
			t0 := time.Now()
			if err := a.term(15 * time.Second); err != nil {
				t.Fatal(err)
			}
			exited := time.Since(t0)
			if !strings.Contains(a.log.String(), "handed off") {
				t.Fatalf("no handoff in a's log:\n%s", tail(a.log.String(), 12))
			}
			b := c.start("b", "")
			r, w := b.eventually(t, 60*time.Second, "o", "dump")
			kv, _ := r.Body["kv"].(map[string]any)
			t.Logf("a exited %s after SIGTERM (%v); b served the object %s after its start, %d keys", exited.Round(time.Millisecond), a.exitErr, w.Round(time.Millisecond), len(kv))
			if len(kv) != 1 {
				t.Fatalf("b: %v", kv)
			}
			if w > 2*time.Second {
				t.Fatalf("b waited %s for the object: no handoff", w)
			}
		})
	}
}
