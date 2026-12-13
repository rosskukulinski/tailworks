package mgmt

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"
)

// TestStoreHostWorkloads (#837): a heartbeat stores the host's active
// deployments next to its live nodes, and a re-registration keeps them.
// SQLite always; Postgres with TW_TEST_POSTGRES_DSN (make test-pg).
func TestStoreHostWorkloads(t *testing.T) {
	t.Parallel()
	forEachStore(t, func(t *testing.T, s *SQLStore) {
		ctx := context.Background()
		h := Host{ID: "h1", Tiers: []string{"process"}, CapacityNodes: 10, LastSeen: 1, CreatedAt: 1, UpdatedAt: 1}
		if err := s.UpsertHost(ctx, h); err != nil {
			t.Fatal(err)
		}
		if g, err := s.GetHost(ctx, "h1"); err != nil || g.Workloads != 0 {
			t.Fatalf("new host: %+v %v", g, err)
		}
		if err := s.TouchHost(ctx, "h1", 5, 2, nil, time.UnixMilli(10)); err != nil {
			t.Fatal(err)
		}
		if g, err := s.GetHost(ctx, "h1"); err != nil || g.Workloads != 2 || g.LiveNodes != 5 {
			t.Fatalf("after heartbeat: %+v %v", g, err)
		}
		h.LastSeen, h.UpdatedAt = 20, 20
		if err := s.UpsertHost(ctx, h); err != nil {
			t.Fatal(err)
		}
		hs, err := s.ListHosts(ctx, Page{})
		if err != nil || len(hs) != 1 || hs[0].Workloads != 2 {
			t.Fatalf("after re-registration: %+v %v", hs, err)
		}
		if err := s.TouchHost(ctx, "nope", 0, 1, nil, time.UnixMilli(30)); err != ErrNotFound {
			t.Fatalf("unknown host: %v", err)
		}
	})
}

// TestHeartbeatWorkloads (#837): mgmt stores the workloads a heartbeat
// reports; a hostd that predates the field gets its live deployments
// counted instead.
func TestHeartbeatWorkloads(t *testing.T) {
	t.Parallel()
	m := newEmbeddedTestMgmt(t)
	ctx := context.Background()
	if _, _, err := m.RegisterHost(ctx, RegisterRequest{HostID: "h1", CapacityNodes: 10, Tiers: []string{"process"}}, "", ""); err != nil {
		t.Fatal(err)
	}
	get := func() Host {
		t.Helper()
		h, err := m.store.GetHost(ctx, "h1")
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	three := 3
	if _, err := m.ReportHostStatus(ctx, "h1", HostReport{LiveNodes: 7, Workloads: &three}); err != nil {
		t.Fatal(err)
	}
	if h := get(); h.Workloads != 3 || h.LiveNodes != 7 {
		t.Fatalf("reported: workloads %d, liveNodes %d", h.Workloads, h.LiveNodes)
	}
	deps := []DeploymentStatus{
		{DeploymentID: "dp_1", Status: "active"},
		{DeploymentID: "dp_2", Status: "starting"},
		{DeploymentID: "dp_3", Status: "crashloop"},
		{DeploymentID: "dp_4", Status: "failed"},
		{DeploymentID: "dp_5", Status: "stopped"},
	}
	if _, err := m.ReportHostStatus(ctx, "h1", HostReport{LiveNodes: 4, Deployments: deps}); err != nil {
		t.Fatal(err)
	}
	if h := get(); h.Workloads != 3 {
		t.Fatalf("counted from deployments: %d, want 3", h.Workloads)
	}
	if _, err := m.Heartbeat(ctx, "h1", 0, nil); err != nil {
		t.Fatal(err)
	}
	if h := get(); h.Workloads != 0 {
		t.Fatalf("idle host: %d", h.Workloads)
	}
}

// TestHostViewEmbedded (#836): the hosts API marks the host embedded in
// the mgmt process; a host on its own node is not.
func TestHostViewEmbedded(t *testing.T) {
	t.Parallel()
	m := newEmbeddedTestMgmt(t)
	ctx := context.Background()
	emb, _, err := m.RegisterHost(WithEmbeddedHost(ctx, "h1"), RegisterRequest{HostID: "h1", CapacityNodes: 5, Tiers: []string{"process"}, PushURL: EmbeddedPushURL}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := m.RegisterHost(ctx, RegisterRequest{HostID: "h2", CapacityNodes: 5, Tiers: []string{"process"}}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	a := &v1api{s: &Server{M: m}}
	r := httptest.NewRequest("GET", "/v1/hosts", nil)
	if v := a.hostView(r, emb); !v.Embedded || v.NodeID != "" || v.DNSName != "" {
		t.Fatalf("embedded host view: %+v", v)
	}
	if v := a.hostView(r, other); v.Embedded {
		t.Fatalf("a host on its own node is marked embedded: %+v", v)
	}
}
