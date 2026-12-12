package hostd_test

import (
	"context"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	"tailscale.com/tailcfg"
)

// TestStatusLeavesOutUndeployed (#835): an undeployed workload leaves the
// host's status (it used to stay as "stopped · lease revoked" until hostd
// restarted), while a workload fenced on heartbeat loss, stopped but still
// assigned here, stays in it as stopped.
func TestStatusLeavesOutUndeployed(t *testing.T) {
	const fenceAfter = 2 * time.Second
	s := startSuiteCapsOpts(t, fakemgmt.Config{}, tailcfg.PeerCapMap{nettest.TestCap: []tailcfg.RawMessage{nettest.TestCapValue}},
		onBackend(hostdtest.BackendReal, func(o *hostdtest.Options) {
			o.FenceAfter, o.HeartbeatEvery = fenceAfter, 100*time.Millisecond
		}))
	e := s.e
	kept := e.Deploy(hostdtest.Fixture("probe"), "kept", nil)
	gone := e.Deploy(hostdtest.Fixture("probe"), "gone", nil)
	e.WaitActive("kept", kept, 60*time.Second)
	e.WaitActive("gone", gone, 60*time.Second)

	if err := e.Mgmt.Do(context.Background(), "DELETE", "/v1/deployments/"+gone, nil, nil); err != nil {
		t.Fatal(err)
	}
	statusUnassignedWait(t, e, 30*time.Second, "the undeployed workload to leave the status", func(ws map[string]hostd.WorkloadStatus) bool {
		_, listed := ws["gone"]
		return !listed && ws["kept"].Status == "active"
	})

	// Heartbeat loss fences "kept" (it has Durable Objects): stopped, but
	// still assigned here, so the operator must see it.
	e.Hooks.SetHeartbeatsDown(true)
	defer e.Hooks.SetHeartbeatsDown(false)
	statusUnassignedWait(t, e, fenceAfter+15*time.Second, "the fenced workload to show as stopped", func(ws map[string]hostd.WorkloadStatus) bool {
		return ws["kept"].Status == "stopped"
	})
	time.Sleep(4 * 100 * time.Millisecond) // a few failed heartbeat ticks
	if w, ok := statusUnassignedWorkloads(e)["kept"]; !ok || w.Status != "stopped" || w.Error != "heartbeat lost" {
		t.Fatalf("fenced workload in status: %+v (listed %v), want stopped · heartbeat lost", w, ok)
	}
}

// statusUnassignedWorkloads is the host's status workloads by name.
func statusUnassignedWorkloads(e *hostdtest.Env) map[string]hostd.WorkloadStatus {
	m := map[string]hostd.WorkloadStatus{}
	for _, w := range e.Host.Status().Workloads {
		m[w.Workload] = w
	}
	return m
}

// statusUnassignedWait polls the host's status until ok holds.
func statusUnassignedWait(t *testing.T, e *hostdtest.Env, timeout time.Duration, what string, ok func(map[string]hostd.WorkloadStatus) bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		ws := statusUnassignedWorkloads(e)
		if ok(ws) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s: %+v", what, ws)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
