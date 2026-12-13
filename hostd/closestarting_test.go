package hostd_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/internal/devreap"
	"github.com/rosskukulinski/tailworks/netd/nettest"
)

// TestCloseStopsStartingWorkerd (#1110): Close while a deploy's workerd is
// still starting (spawned, not yet answering its health check, so the
// workload hasn't switched to it) stops that workerd. Close used to stop
// only the workloads' active instances: the deploy then switched to the new
// one on the closed host, and its workerd outlived hostd. In tests it also
// outlived the env's dir and the test binary (a move target's deploy still
// starting when the test ended, "run-h2", was most of the leaks #1110
// counted).
func TestCloseStopsStartingWorkerd(t *testing.T) {
	t.Parallel()
	wd, err := nettest.WorkerdBinary()
	if err != nil {
		t.Skip(err)
	}
	// The start stays in flight: the wrapper marks that hostd spawned it,
	// then waits before it execs workerd.
	tmp := t.TempDir()
	spawned, wrap := filepath.Join(tmp, "spawned"), filepath.Join(tmp, "workerd")
	script := "#!/bin/sh\nif [ \"$1\" = serve ]; then touch " + spawned + "; sleep 3; fi\nexec " + wd + " \"$@\"\n"
	if err := os.WriteFile(wrap, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctl, err := nettest.StartControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)
	e := hostdtest.Start(t, hostdtest.Options{Fake: fakemgmt.Config{StaticKey: nettest.DummyKey}, Ephemeral: true,
		Sandbox: hostd.SandboxNone, Workerd: wrap,
		Tenant: mgmtapi.Tenant{Tailnet: "a.ts.net", ControlURL: ctl.URL, MintMode: "static"}})
	e.Deploy(hostdtest.Fixture("probe"), "probe", nil)
	// Not a bound under test: how long the deploy may take to spawn workerd.
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(spawned); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("hostd never spawned workerd: %+v", e.Host.Status().Workloads)
		}
	}
	e.Host.Close()
	// The deploy then ends one way or the other: it fails (its instance was
	// stopped) or, without the fix, switches to the workerd once it answers.
	var st hostd.WorkloadStatus
	for deadline := time.Now().Add(60 * time.Second); st.Status != "failed" && st.Status != "active"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the deploy never ended after Close: %+v", st)
		}
		for _, w := range e.Host.Status().Workloads {
			if w.Workload == "probe" {
				st = w
			}
		}
	}
	if pids := devreap.Processes(e.Dir, "sh"); len(pids) > 0 {
		t.Errorf("Close left workerd running for %s: pids %v; the deploy %s (%s)", e.Dir, pids, st.Status, st.Error)
	}
	if st.Status != "failed" || !strings.Contains(st.Error, "stopped") {
		t.Errorf("deploy after Close: %s %q, want failed: instance stopped", st.Status, st.Error)
	}
}
