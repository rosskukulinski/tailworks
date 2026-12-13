//go:build e2emultimgmt

package multimgmt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMM_HarnessRestartAfterExit: the harness starts again a replica whose
// process exited on its own (#1065). running reported such a replica down,
// but start refused it as "already running" because only stop forgot the
// process, so a scenario's quiescence step (start every replica that isn't
// running) failed the test on the harness instead of on an invariant.
//
// r0's Postgres proxy refuses every connection, as it does when its own dial
// to Postgres fails (the #1065 run ran out of ephemeral ports), so tw-mgmt
// exits at start. With the store back, start must run r0 again and r0 must
// become ready.
func TestMM_HarnessRestartAfterExit(t *testing.T) {
	r := newRun(t, "harness-restart")
	c := newCluster(t, r, 1)
	c.proxy(0).set("reset", 0)
	c.start(0)
	select {
	case <-c.replicas[0].exited:
	case <-time.After(60 * time.Second):
		t.Fatal("r0 still runs 60 s after starting with its store refusing connections; it should exit at start (see r0.log)")
	}
	if c.running(0) {
		t.Fatal("running(0) is true after r0's process exited")
	}
	c.proxy(0).set("pass", 0)
	c.start(0) // the quiescence step; before #1065 it failed: "replica 0 already running"
	if _, err := c.waitReady(0, 60*time.Second); err != nil {
		t.Fatalf("r0 started again: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(r.dir, "r0.log"))
	log := string(b)
	if ex := strings.Index(log, "=== exited ("); ex < 0 || ex > strings.LastIndex(log, "=== start") {
		t.Errorf("r0.log should note the exit before the second start:\n%s", log)
	}
}
