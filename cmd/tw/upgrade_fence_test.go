package main

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

const fenceWarningTail = " if mgmt is down longer than 30 s (fence); see docs/upgrading.md"

// TestFenceWarning (issue #909): the warning counts the deployments the
// fence would stop (stateful, and running or about to), and is silent for
// stateless workloads and `"fence": "never"` classes (fence false).
func TestFenceWarning(t *testing.T) {
	t.Parallel()
	before := snap(
		upgradeDeployment{DeploymentID: "dp_chat", Workload: "chat", Status: "active", Fence: true},
		upgradeDeployment{DeploymentID: "dp_cron", Workload: "cron", Status: "starting", Fence: true},
		upgradeDeployment{DeploymentID: "dp_api", Workload: "api", Status: "active"},                          // stateless
		upgradeDeployment{DeploymentID: "dp_old", Workload: "chat", Status: "superseded", Fence: true},        // replaced
		upgradeDeployment{DeploymentID: "dp_gone", Workload: "gone", Status: "stopped", Fence: true},          // undeployed
		upgradeDeployment{DeploymentID: "dp_bad", Workload: "bad", Status: "failed", Fence: true, Error: "x"}, // never ran
	)
	if got, want := fenceWarning(before), "2 stateful workloads pause"+fenceWarningTail; got != want {
		t.Fatalf("fenceWarning = %q, want %q", got, want)
	}
	one := snap(upgradeDeployment{DeploymentID: "dp_chat", Workload: "chat", Status: "active", Fence: true})
	if got, want := fenceWarning(one), "1 stateful workload pauses"+fenceWarningTail; got != want {
		t.Fatalf("one: fenceWarning = %q, want %q", got, want)
	}
	// Every class "fence": "never", or no Durable Objects at all: mgmt
	// sends fence false, and there is nothing to warn about.
	never := snap(
		upgradeDeployment{DeploymentID: "dp_a", Workload: "a", Status: "active", Fence: false},
		upgradeDeployment{DeploymentID: "dp_b", Workload: "b", Status: "active"},
	)
	if got := fenceWarning(never); got != "" {
		t.Fatalf("fence never: warning %q, want none", got)
	}
	if got := fenceWarning(nil); got != "" {
		t.Fatalf("nil snapshot: warning %q, want none", got)
	}
	// The plan carries it after the not-active lines.
	w := preUpgradeWarnings(snap(
		upgradeDeployment{DeploymentID: "dp_chat", Workload: "chat", Status: "active", Fence: true},
		upgradeDeployment{DeploymentID: "dp_bad", Workload: "bad", Status: "failed", Error: "boom"},
	))
	if len(w) != 2 || !strings.HasPrefix(w[0], "workload bad is failed (boom) before the upgrade") || w[1] != "1 stateful workload pauses"+fenceWarningTail {
		t.Fatalf("preUpgradeWarnings = %q", w)
	}
	if w := preUpgradeWarnings(never); len(w) != 0 {
		t.Fatalf("preUpgradeWarnings(never) = %q, want none", w)
	}
}

// TestFenceWarningFromMgmt: the snapshot reads `fence` from
// GET /v1/deployments (a mgmt from before the field leaves it false), and
// the live run prints the warning as one stderr line, not in --json mode.
func TestFenceWarningFromMgmt(t *testing.T) {
	dir := fakeLinkedMgmt(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/deployments" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"items":[
			{"deploymentID":"dp_chat","workload":"chat","status":"active","fence":true},
			{"deploymentID":"dp_api","workload":"api","status":"active","fence":false},
			{"deploymentID":"dp_legacy","workload":"legacy","status":"active"},
			{"deploymentID":"dp_old","workload":"chat","status":"superseded","fence":true}],"nextCursor":null}`)
	})
	s, err := openState(dir)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshotDeployments(s)
	if before == nil || len(before) != 4 {
		t.Fatalf("snapshot = %v, want 4 deployments", before)
	}
	if !before["dp_chat"].Fence || before["dp_api"].Fence || before["dp_legacy"].Fence {
		t.Fatalf("fence decoded wrong: %+v", before)
	}
	want := "warning: 1 stateful workload pauses" + fenceWarningTail + "\n"
	if got := captureStderr(t, func() { warnFence(false, before) }); got != want {
		t.Fatalf("stderr = %q, want %q", got, want)
	}
	if got := captureStderr(t, func() { warnFence(true, before) }); got != "" {
		t.Fatalf("--json: stderr = %q, want nothing", got)
	}
	if got := captureStderr(t, func() { warnFence(false, nil) }); got != "" {
		t.Fatalf("mgmt not answering: stderr = %q, want nothing", got)
	}
}

// captureStderr runs fn with os.Stderr redirected and returns what it wrote.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	fn()
	w.Close()
	os.Stderr = old
	return <-done
}
