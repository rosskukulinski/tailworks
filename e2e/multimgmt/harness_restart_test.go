//go:build e2emultimgmt

package multimgmt

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMM_HarnessRestartAfterExit: how the harness handles a replica whose
// process exited on its own (#1065). running reported such a replica down,
// but start refused it as "already running" because only stop forgot the
// process, so a scenario's quiescence step (start every replica that isn't
// running) failed the test on the harness instead of on an invariant.
//
//  1. An error exit. r0's Postgres proxy refuses every connection, as it
//     does when its own dial to Postgres fails (the #1065 run ran out of
//     ephemeral ports), so tw-mgmt exits 1 at start: logged, not a crash.
//     stop on the exited r0 notes the exit and records no SIGKILL (I3's
//     kill times); start runs r0 again once the store answers.
//  2. A crash. SIGABRT makes the Go runtime report r0's goroutines and exit
//     2, as a panic does. start reports it (in a scenario, that fails the
//     test, which goes on) and runs r0 again.
func TestMM_HarnessRestartAfterExit(t *testing.T) {
	r := newRun(t, "harness-restart")
	c := newCluster(t, r, 1)
	rp := c.replicas[0]
	exited := func(after string) {
		t.Helper()
		select {
		case <-rp.exited:
		case <-time.After(60 * time.Second):
			t.Fatalf("r0 still runs 60 s after %s (see r0.log)", after)
		}
		if c.running(0) {
			t.Fatal("running(0) is true after r0's process exited")
		}
	}

	// 1. An error exit.
	c.proxy(0).set("reset", 0)
	c.start(0)
	exited("starting with its store refusing connections")
	c.stop(0, syscall.SIGKILL)
	if k := c.killTimes()[0]; len(k) > 0 {
		t.Errorf("stop recorded a SIGKILL of r0, which had exited on its own: %v", k)
	}
	b, _ := os.ReadFile(filepath.Join(r.dir, "r0.log"))
	if log := string(b); !strings.Contains(log, "=== exited (exit status 1)") || strings.Contains(log, "=== stopped") {
		t.Errorf("r0.log should note the exit, not a stop:\n%s", log)
	}
	c.start(0)
	exited("starting again with its store still refusing connections")
	c.proxy(0).set("pass", 0)
	c.start(0) // the quiescence step; before #1065 it failed: "replica 0 already running"
	if _, err := c.waitReady(0, 60*time.Second); err != nil {
		t.Fatalf("r0 started again: %v", err)
	}

	// 2. A crash.
	c.signal(0, syscall.SIGABRT)
	exited("SIGABRT")
	state := rp.cmd.ProcessState.String()
	var reports []string
	c.onCrash = func(report string) { reports = append(reports, report) }
	c.start(0)
	c.onCrash = nil
	if len(reports) != 1 || !strings.HasPrefix(reports[0], "replica 0 crashed ("+state+";") || !strings.Contains(reports[0], "SIGABRT: abort") {
		t.Errorf("start should report r0's crash once, with its exit state (%s) and the runtime's report; got %q", state, reports)
	}
	if _, err := c.waitReady(0, 60*time.Second); err != nil {
		t.Fatalf("r0 started again after its crash: %v", err)
	}
}
