package mgmt

import (
	"context"
	"testing"
	"time"
)

// Store side of #600: the workload's last cron minute only moves forward,
// and only the host a deployment is on can move it. SQLite always;
// Postgres with TW_TEST_POSTGRES_DSN (make test-pg).
func TestStoreCronLast(t *testing.T) {
	t.Parallel()
	forEachStore(t, func(t *testing.T, s *SQLStore) {
		ctx := context.Background()
		for _, d := range []Deployment{
			{ID: "dp_c1", TenantID: "tn", Workload: "web", HostID: "h1", Epoch: 1, CreatedAt: 1},
			{ID: "dp_c2", TenantID: "tn", Workload: "web", HostID: "h2", Epoch: 2, CreatedAt: 2},
		} {
			if err := s.CreateDeployment(ctx, d); err != nil {
				t.Fatal(err)
			}
		}
		get := func() int64 {
			t.Helper()
			ms, err := s.CronLast(ctx, "tn", "web")
			if err != nil {
				t.Fatal(err)
			}
			return ms
		}
		if ms := get(); ms != 0 {
			t.Fatalf("none reported: %d", ms)
		}
		steps := []struct {
			host, dep string
			minute    int64
			want      int64
		}{
			{"h1", "dp_c1", 120_000, 120_000},
			{"h1", "dp_c1", 180_000, 180_000},
			{"h1", "dp_c1", 60_000, 180_000},  // never back
			{"h2", "dp_c1", 600_000, 180_000}, // not h2's deployment
			{"h1", "dp_nope", 600_000, 180_000},
			{"h2", "dp_c2", 240_000, 240_000}, // the new host's deployment of the workload
		}
		for i, st := range steps {
			if err := s.AdvanceCronLast(ctx, st.host, st.dep, st.minute); err != nil {
				t.Fatalf("step %d: %v", i, err)
			}
			if ms := get(); ms != st.want {
				t.Fatalf("step %d (%s %s %d): %d, want %d", i, st.host, st.dep, st.minute, ms, st.want)
			}
		}
		if ms, err := s.CronLast(ctx, "tn", "other"); err != nil || ms != 0 {
			t.Fatalf("another workload: %d %v", ms, err)
		}
	})
}

// TestCronLastHandedToNewHost (#600): the minute the old host reported in
// its heartbeat is in the moved workload's assignment on the new host.
func TestCronLastHandedToNewHost(t *testing.T) {
	t.Parallel()
	m, tn := tierTestMgmt(t)
	ctx := context.Background()
	for _, id := range []string{"h1", "h2"} {
		if _, _, err := m.RegisterHost(ctx, RegisterRequest{HostID: id, CapacityNodes: 100, Tiers: []string{"process"}, Arch: "amd64"}, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{"tailworks.jsonc": `{ "tailnet": { "tags": ["tag:tw-web"] } }`, "index.js": "export default {}"}
	dep, err := m.Deploy(ctx, DeployRequest{TenantID: tn.ID, Workload: "w", Bundle: makeBundle(t, files), Host: "h1"})
	if err != nil || dep.Host != "h1" {
		t.Fatalf("deploy: %+v %v", dep, err)
	}
	ran := m.now().Truncate(time.Minute)
	report := func(host, depID string, minute int64) {
		t.Helper()
		if _, err := m.ReportHostStatus(ctx, host, HostReport{Deployments: []DeploymentStatus{{DeploymentID: depID, Status: "active", CronLast: minute}}}); err != nil {
			t.Fatal(err)
		}
	}
	report("h1", dep.DeploymentID, ran.UnixMilli())
	// A minute far ahead of mgmt's clock (h1's clock was fast) is not kept.
	report("h1", dep.DeploymentID, ran.Add(time.Hour).UnixMilli())

	moved, err := m.Deploy(ctx, DeployRequest{TenantID: tn.ID, Workload: "w", Bundle: makeBundle(t, files), Host: "h2", Replace: true})
	if err != nil || moved.Host != "h2" {
		t.Fatalf("move: %+v %v", moved, err)
	}
	as, err := m.Assignments(ctx, "h2")
	if err != nil || len(as) != 1 {
		t.Fatalf("h2 assignments: %+v %v", as, err)
	}
	if as[0].CronLast != ran.UnixMilli() {
		t.Fatalf("assignment cronLast = %d, want %d (the minute h1 ran)", as[0].CronLast, ran.UnixMilli())
	}
}
