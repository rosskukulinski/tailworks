package mgmt

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"
)

// cronHandoverRig: h1 is a host in this process whose push API answers a
// cron handover with ran (the minute it ran a moment ago and hasn't
// heartbeated yet); h2 is where the workload moves.
type cronHandoverRig struct {
	m      *Mgmt
	tn     Tenant
	mu     sync.Mutex
	reqs   []cronHandoverRequest
	answer func(req cronHandoverRequest) (int, cronHandoverResponse)
}

func newCronHandoverRig(t *testing.T) *cronHandoverRig {
	t.Helper()
	m, tn := tierTestMgmt(t)
	ctx := context.Background()
	if _, _, err := m.RegisterHost(WithEmbeddedHost(ctx, "h1"), RegisterRequest{HostID: "h1", CapacityNodes: 100, Tiers: []string{"process"}, Arch: "amd64", PushURL: EmbeddedPushURL}, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.RegisterHost(ctx, RegisterRequest{HostID: "h2", CapacityNodes: 100, Tiers: []string{"process"}, Arch: "amd64"}, "", ""); err != nil {
		t.Fatal(err)
	}
	rig := &cronHandoverRig{m: m, tn: tn}
	m.SetInProcessPush("h1", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/push/cron-handover" {
			w.WriteHeader(200) // /v1/push/assignments
			return
		}
		var req cronHandoverRequest
		json.NewDecoder(r.Body).Decode(&req)
		rig.mu.Lock()
		rig.reqs = append(rig.reqs, req)
		answer := rig.answer
		rig.mu.Unlock()
		code, res := answer(req)
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(res)
	}))
	return rig
}

func (rig *cronHandoverRig) requests() []cronHandoverRequest {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	return append([]cronHandoverRequest(nil), rig.reqs...)
}

func cronBundle(t *testing.T, crons string) []byte {
	return makeBundle(t, map[string]string{
		"tailworks.jsonc": `{ "tailnet": { "tags": ["tag:tw-web"] } }`,
		"wrangler.jsonc":  `{ "name": "w", "main": "index.js", "triggers": { "crons": [` + crons + `] } }`,
		"index.js":        "export default { scheduled() {} }",
	})
}

// TestCronHandoverOnMove (#1130, the nightly e2e-dataplane-cron of
// 2026-12-15): a planned move a moment after the old host ran a minute,
// inside one heartbeat interval, so no heartbeat reported it. mgmt takes
// the minute from the old host before it moves the lease, and the new
// host's assignment carries it (hostd:TestCronHandoverOnMove is the
// hosts' side).
func TestCronHandoverOnMove(t *testing.T) {
	t.Parallel()
	rig := newCronHandoverRig(t)
	m, ctx := rig.m, context.Background()
	b := cronBundle(t, `"* * * * *"`)
	dep, err := m.Deploy(ctx, DeployRequest{TenantID: rig.tn.ID, Workload: "w", Bundle: b, Host: "h1"})
	if err != nil || dep.Host != "h1" {
		t.Fatalf("deploy: %+v %v", dep, err)
	}
	// h1's last heartbeat reported the minute before; it ran this one since.
	ran := m.now().Truncate(time.Minute)
	if _, err := m.ReportHostStatus(ctx, "h1", HostReport{Deployments: []DeploymentStatus{{DeploymentID: dep.DeploymentID, Status: "active", CronLast: ran.Add(-time.Minute).UnixMilli()}}}); err != nil {
		t.Fatal(err)
	}
	rig.answer = func(cronHandoverRequest) (int, cronHandoverResponse) {
		return 200, cronHandoverResponse{DeploymentID: dep.DeploymentID, CronLast: ran.UnixMilli()}
	}

	moved, err := m.Deploy(ctx, DeployRequest{TenantID: rig.tn.ID, Workload: "w", Bundle: b, Host: "h2", Replace: true})
	if err != nil || moved.Host != "h2" || moved.Epoch != dep.Epoch+1 {
		t.Fatalf("move: %+v %v", moved, err)
	}
	if rs := rig.requests(); len(rs) != 1 || rs[0] != (cronHandoverRequest{TenantID: rig.tn.ID, Workload: "w", Epoch: dep.Epoch}) {
		t.Fatalf("handover requests: %+v", rs)
	}
	as, err := m.Assignments(ctx, "h2")
	if err != nil || len(as) != 1 {
		t.Fatalf("h2 assignments: %+v %v", as, err)
	}
	if as[0].CronLast != ran.UnixMilli() {
		t.Fatalf("assignment cronLast = %v, want %v (the minute h1 ran just before the move)", time.UnixMilli(as[0].CronLast).UTC(), ran)
	}
}

// TestCronHandoverFallback: a move whose bundle has no cron triggers asks
// the old host nothing (no added latency), and an old host that doesn't
// answer leaves the move as before: it goes ahead with the minute the
// heartbeats reported.
func TestCronHandoverFallback(t *testing.T) {
	t.Parallel()
	rig := newCronHandoverRig(t)
	m, ctx := rig.m, context.Background()
	rig.answer = func(cronHandoverRequest) (int, cronHandoverResponse) { return 503, cronHandoverResponse{} }

	plain := makeBundle(t, map[string]string{"tailworks.jsonc": `{ "tailnet": { "tags": ["tag:tw-web"] } }`, "index.js": "export default {}"})
	if _, err := m.Deploy(ctx, DeployRequest{TenantID: rig.tn.ID, Workload: "plain", Bundle: plain, Host: "h1"}); err != nil {
		t.Fatal(err)
	}
	if d, err := m.Deploy(ctx, DeployRequest{TenantID: rig.tn.ID, Workload: "plain", Bundle: plain, Host: "h2", Replace: true}); err != nil || d.Host != "h2" {
		t.Fatalf("move without crons: %+v %v", d, err)
	}
	if rs := rig.requests(); len(rs) != 0 {
		t.Fatalf("a move without cron triggers asked for a handover: %+v", rs)
	}

	b := cronBundle(t, `"*/5 * * * *"`)
	dep, err := m.Deploy(ctx, DeployRequest{TenantID: rig.tn.ID, Workload: "w", Bundle: b, Host: "h1"})
	if err != nil {
		t.Fatal(err)
	}
	reported := m.now().Truncate(time.Minute).UnixMilli()
	if _, err := m.ReportHostStatus(ctx, "h1", HostReport{Deployments: []DeploymentStatus{{DeploymentID: dep.DeploymentID, Status: "active", CronLast: reported}}}); err != nil {
		t.Fatal(err)
	}
	moved, err := m.Deploy(ctx, DeployRequest{TenantID: rig.tn.ID, Workload: "w", Bundle: b, Host: "h2", Replace: true})
	if err != nil || moved.Host != "h2" {
		t.Fatalf("move with the old host not answering: %+v %v", moved, err)
	}
	if rs := rig.requests(); len(rs) != 1 {
		t.Fatalf("handover requests: %+v", rs)
	}
	as, err := m.Assignments(ctx, "h2")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range as {
		if a.Workload == "w" && a.CronLast != reported {
			t.Fatalf("assignment cronLast = %d, want the heartbeat's %d", a.CronLast, reported)
		}
	}
}

// TestCronHandoverReleasedOnFailedMove: when the lease moves under the
// deploy after the old host handed over (another deploy won), the move
// fails and mgmt gives the old host its triggers back.
func TestCronHandoverReleasedOnFailedMove(t *testing.T) {
	t.Parallel()
	rig := newCronHandoverRig(t)
	m, ctx := rig.m, context.Background()
	b := cronBundle(t, `"* * * * *"`)
	dep, err := m.Deploy(ctx, DeployRequest{TenantID: rig.tn.ID, Workload: "w", Bundle: b, Host: "h1"})
	if err != nil {
		t.Fatal(err)
	}
	rig.answer = func(req cronHandoverRequest) (int, cronHandoverResponse) {
		if !req.Release {
			// A concurrent deploy renews the lease at the next epoch.
			if _, err := m.store.MoveLease(ctx, LeaseName(rig.tn.ID, "w"), "h1", req.Epoch, "h1", NamespaceLeaseTTL, m.now()); err != nil {
				t.Errorf("bump the lease: %v", err)
			}
		}
		return 200, cronHandoverResponse{DeploymentID: dep.DeploymentID}
	}
	if _, err := m.Deploy(ctx, DeployRequest{TenantID: rig.tn.ID, Workload: "w", Bundle: b, Host: "h2", Replace: true}); err == nil || asAPIError(err).Code != "lease_changed" {
		t.Fatalf("move under a changed lease: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		rs := rig.requests()
		if len(rs) == 2 && rs[1] == (cronHandoverRequest{TenantID: rig.tn.ID, Workload: "w", Epoch: dep.Epoch, Release: true}) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no release after the failed move: %+v", rs)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
