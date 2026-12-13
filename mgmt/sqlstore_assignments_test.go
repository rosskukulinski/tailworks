package mgmt

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// assignmentsRef is what Assignments computed before #898: the host's
// latest deployments, then one GetLease per deployment. The batched join
// must return exactly this.
func assignmentsRef(t *testing.T, s *SQLStore, host string) []Deployment {
	t.Helper()
	ctx := context.Background()
	ds, err := s.latestDeployments(ctx, "AND d.host_id=?", host)
	if err != nil {
		t.Fatal(err)
	}
	var out []Deployment
	for _, d := range ds {
		l, err := s.GetLease(ctx, LeaseName(d.TenantID, d.Workload))
		if err != nil || l.Holder != host {
			continue
		}
		d.Epoch, d.LeaseSince = l.Epoch, l.Since
		out = append(out, d)
	}
	return out
}

// seedAssignments builds a store with every shape Assignments must get
// right: superseded deployments, a workload moved to another host, a
// released lease, a lease re-acquired at a higher epoch, an expired lease
// still held, a lease held by another host, two tenants with the same
// workload name, a host with nothing, and cron minutes for some.
func seedAssignments(t *testing.T, s *SQLStore) {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	dep := func(id, tenant, wl, host string, created int64) {
		if err := s.CreateDeployment(ctx, Deployment{ID: id, TenantID: tenant, Workload: wl, HostID: host, Epoch: 1, Fence: true,
			Namespaces: []ClassConfig{{Class: "A", Tags: []string{"tag:a"}}}, Bundle: []byte{1}, CreatedAt: created}); err != nil {
			t.Fatal(err)
		}
	}
	acquire := func(tenant, wl, host string) Lease {
		l, err := s.AcquireLease(ctx, LeaseName(tenant, wl), host, time.Minute, now)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	// w1: redeployed on h1 (d1 superseded by d2).
	dep("d1", "tn", "w1", "h1", 100)
	dep("d2", "tn", "w1", "h1", 200)
	acquire("tn", "w1", "h1")
	// w2: undeployed (lease released).
	dep("d3", "tn", "w2", "h1", 100)
	l := acquire("tn", "w2", "h1")
	if err := s.ReleaseLease(ctx, l.Name, "h1", l.Epoch); err != nil {
		t.Fatal(err)
	}
	// w3: moved from h1 to h2 (new deployment, MoveLease).
	dep("d4", "tn", "w3", "h1", 100)
	l = acquire("tn", "w3", "h1")
	dep("d5", "tn", "w3", "h2", 300)
	if _, err := s.MoveLease(ctx, l.Name, "h1", l.Epoch, "h2", time.Minute, now); err != nil {
		t.Fatal(err)
	}
	// w4: lease re-acquired by h1 (epoch 2).
	dep("d6", "tn", "w4", "h1", 100)
	acquire("tn", "w4", "h1")
	acquire("tn", "w4", "h1")
	// w5: on h2, lease expired but still h2's (Assignments doesn't check expiry).
	dep("d7", "tn", "w5", "h2", 100)
	if _, err := s.AcquireLease(ctx, LeaseName("tn", "w5"), "h2", -time.Hour, now); err != nil {
		t.Fatal(err)
	}
	// w6: deployed to h1 but its lease is h3's (a disagreement; not h1's).
	dep("d8", "tn", "w6", "h1", 100)
	acquire("tn", "w6", "h3")
	// w7: deployed to h2, no lease at all.
	dep("d9", "tn", "w7", "h2", 100)
	// Another tenant's w1, on h2.
	dep("d10", "tn2", "w1", "h2", 150)
	acquire("tn2", "w1", "h2")
	// Cron minutes for w1 (tn) and w5.
	for _, c := range []struct {
		host, dep string
		minute    int64
	}{{"h1", "d2", 60_000}, {"h2", "d7", 120_000}} {
		if err := s.AdvanceCronLast(ctx, c.host, c.dep, c.minute); err != nil {
			t.Fatal(err)
		}
	}
}

// TestStoreAssignmentsBatched (#898): the one-join Assignments returns
// what the per-deployment lookups did, on every shape of store, with the
// lease's epoch and since and the workload's cron minute.
func TestStoreAssignmentsBatched(t *testing.T) {
	t.Parallel()
	for name, s := range storesUnderTest(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			seedAssignments(t, s)
			wantIDs := map[string][]string{"h1": {"d6", "d2"}, "h2": {"d7", "d10", "d5"}, "h3": nil, "h4": nil} // oldest first
			for host, ids := range wantIDs {
				got, err := s.Assignments(ctx, host)
				if err != nil {
					t.Fatal(err)
				}
				want := assignmentsRef(t, s, host)
				if len(got) != len(want) || len(got) != len(ids) {
					t.Fatalf("%s: %d assignments, reference %d, want %v", host, len(got), len(want), ids)
				}
				for i := range got {
					g, w := got[i], want[i]
					if g.ID != ids[i] || g.ID != w.ID || g.Epoch != w.Epoch || g.LeaseSince != w.LeaseSince || g.HostID != host || g.TenantID != w.TenantID || g.Workload != w.Workload {
						t.Fatalf("%s[%d]: got %s epoch %d since %d, reference %s epoch %d since %d (want id %s)", host, i, g.ID, g.Epoch, g.LeaseSince, w.ID, w.Epoch, w.LeaseSince, ids[i])
					}
					cron, err := s.CronLast(ctx, g.TenantID, g.Workload)
					if err != nil || g.CronLast != cron {
						t.Fatalf("%s: cron minute %d, CronLast says %d (%v)", g.ID, g.CronLast, cron, err)
					}
					if len(g.Namespaces) != 1 || !g.Fence || g.CreatedAt == 0 {
						t.Fatalf("%s: columns not scanned: %+v", g.ID, g)
					}
				}
			}
			// The re-acquired lease reports its epoch, not the deployment's.
			as, _ := s.Assignments(ctx, "h1")
			if as[0].ID != "d6" || as[0].Epoch != 2 || as[1].ID != "d2" || as[1].Epoch != 1 {
				t.Fatalf("w4 epoch 2, w1 epoch 1: %+v", as)
			}
		})
	}
}

// TestStoreAssignmentsVersion (#898): the version is stable while the
// assignments are, and changes with every change to them, and only those.
func TestStoreAssignmentsVersion(t *testing.T) {
	t.Parallel()
	for name, s := range storesUnderTest(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			now := time.Now()
			version := func(host string) string {
				v, err := s.AssignmentsVersion(ctx, host)
				if err != nil || v == "" {
					t.Fatalf("version %s: %q %v", host, v, err)
				}
				return v
			}
			empty := version("h1")
			if version("h1") != empty || version("h9") != empty {
				t.Fatal("an empty set has one version")
			}
			dep := func(id, wl string, created int64) {
				if err := s.CreateDeployment(ctx, Deployment{ID: id, TenantID: "tn", Workload: wl, HostID: "h1", Epoch: 1,
					Namespaces: []ClassConfig{{Class: "A"}}, Bundle: []byte{1}, CreatedAt: created}); err != nil {
					t.Fatal(err)
				}
			}
			dep("d1", "w1", 100)
			if version("h1") != empty {
				t.Fatal("a deployment without a lease is not an assignment")
			}
			l, err := s.AcquireLease(ctx, LeaseName("tn", "w1"), "h1", time.Minute, now)
			if err != nil {
				t.Fatal(err)
			}
			v1 := version("h1")
			if v1 == empty {
				t.Fatal("a new assignment keeps the version")
			}
			// What a heartbeat does leaves it alone.
			if err := s.TouchHost(ctx, "h1", 1, 1, nil, now); err != nil && !errors.Is(err, ErrNotFound) {
				t.Fatal(err)
			}
			if err := s.SetDeploymentStatuses(ctx, "h1", []DeploymentStatus{{DeploymentID: "d1", Status: "active"}}, now.UnixMilli()); err != nil {
				t.Fatal(err)
			}
			if _, err := s.RenewLeases(ctx, "h1", []LeaseRenewal{{l.Name, l.Epoch}}, time.Minute, now.Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			if err := s.AdvanceCronLast(ctx, "h1", "d1", 60_000); err != nil {
				t.Fatal(err)
			}
			if version("h1") != v1 {
				t.Fatal("a heartbeat's writes changed the version")
			}
			// A redeploy (new deployment of the same workload).
			dep("d2", "w1", 200)
			v2 := version("h1")
			if v2 == v1 {
				t.Fatal("a redeploy kept the version")
			}
			// The lease re-acquired (epoch 2).
			if _, err := s.AcquireLease(ctx, LeaseName("tn", "w1"), "h1", time.Minute, now); err != nil {
				t.Fatal(err)
			}
			v3 := version("h1")
			if v3 == v2 {
				t.Fatal("a new epoch kept the version")
			}
			// A second workload.
			dep("d3", "w2", 300)
			if _, err := s.AcquireLease(ctx, LeaseName("tn", "w2"), "h1", time.Minute, now); err != nil {
				t.Fatal(err)
			}
			v4 := version("h1")
			if v4 == v3 || version("h1") != v4 {
				t.Fatal("a second assignment: version unchanged or unstable")
			}
			// w2 moves to h2: h1 loses it, h2 gains it.
			l2, _ := s.GetLease(ctx, LeaseName("tn", "w2"))
			dep4 := Deployment{ID: "d4", TenantID: "tn", Workload: "w2", HostID: "h2", Epoch: l2.Epoch + 1, Namespaces: []ClassConfig{{Class: "A"}}, Bundle: []byte{1}, CreatedAt: 400}
			if err := s.CreateDeployment(ctx, dep4); err != nil {
				t.Fatal(err)
			}
			h2Before := version("h2")
			if _, err := s.MoveLease(ctx, l2.Name, "h1", l2.Epoch, "h2", time.Minute, now); err != nil {
				t.Fatal(err)
			}
			if version("h1") != v3 {
				t.Fatalf("h1 after the move: %s, want back to %s (w1 at epoch 2 only)", version("h1"), v3)
			}
			if version("h2") == h2Before {
				t.Fatal("h2 gained w2 and kept its version")
			}
			// Released: h1 is back to empty.
			lw1, _ := s.GetLease(ctx, LeaseName("tn", "w1"))
			if err := s.ReleaseLease(ctx, lw1.Name, "h1", lw1.Epoch); err != nil {
				t.Fatal(err)
			}
			if version("h1") != empty {
				t.Fatal("no assignments left, but not the empty version")
			}
		})
	}
}

// TestStoreRenewLeasesBatch (#898): one statement renews exactly the
// leases RenewLease would renew one by one, across the batch size.
func TestStoreRenewLeasesBatch(t *testing.T) {
	t.Parallel()
	for name, s := range storesUnderTest(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			now := time.Now()
			acquire := func(name, host string) Lease {
				l, err := s.AcquireLease(ctx, name, host, time.Minute, now)
				if err != nil {
					t.Fatal(err)
				}
				return l
			}
			acquire("tn/a", "h1")
			acquire("tn/b", "h1")
			acquire("tn/b", "h1") // epoch 2
			acquire("tn/c", "h2")
			d := acquire("tn/d", "h1")
			if err := s.ReleaseLease(ctx, d.Name, "h1", d.Epoch); err != nil {
				t.Fatal(err)
			}
			ls := []LeaseRenewal{{"tn/a", 1}, {"tn/b", 1}, {"tn/b", 2}, {"tn/c", 1}, {"tn/d", 1}, {"tn/zz", 1}, {"tn/a", 1}}
			later := now.Add(10 * time.Second)
			renewed, err := s.RenewLeases(ctx, "h1", ls, time.Minute, later)
			if err != nil {
				t.Fatal(err)
			}
			got := map[LeaseRenewal]Lease{}
			for _, l := range renewed {
				got[LeaseRenewal{l.Name, l.Epoch}] = l
			}
			if len(renewed) != 2 || got[LeaseRenewal{"tn/a", 1}].ExpiresAt != later.Add(time.Minute).UnixMilli() || got[LeaseRenewal{"tn/b", 2}].Holder != "h1" {
				t.Fatalf("renewed %+v", renewed)
			}
			// Parity: RenewLease succeeds for exactly the renewed entries.
			for _, r := range ls {
				_, err := s.RenewLease(ctx, r.Name, "h1", r.Epoch, time.Minute, later)
				if _, ok := got[r]; ok != (err == nil) {
					t.Fatalf("%v: RenewLease %v, batch renewed %v", r, err, ok)
				}
			}
			// Nothing to renew: nothing renewed, no error.
			if out, err := s.RenewLeases(ctx, "h1", nil, time.Minute, later); err != nil || len(out) != 0 {
				t.Fatalf("empty: %v %v", out, err)
			}
			// An empty holder renews nothing (RenewLease's holder<>'' guard).
			if out, err := s.RenewLeases(ctx, "", []LeaseRenewal{{"tn/d", 1}}, time.Minute, later); err != nil || len(out) != 0 {
				t.Fatalf("empty holder: %v %v", out, err)
			}
			// Across the batch size: every lease renewed once.
			n := 2*batchRows + 7
			many := make([]LeaseRenewal, 0, n)
			for i := 0; i < n; i++ {
				l := acquire(fmt.Sprintf("tn/m%04d", i), "h1")
				many = append(many, LeaseRenewal{l.Name, l.Epoch})
			}
			renewed, err = s.RenewLeases(ctx, "h1", many, time.Minute, later)
			if err != nil || len(renewed) != n {
				t.Fatalf("%d of %d renewed: %v", len(renewed), n, err)
			}
		})
	}
}

// TestStoreSetDeploymentStatuses (#898): one statement does what
// SetDeploymentStatus and MarkDeploymentActive did per deployment: the
// host's deployments take the reported status, the first "active" is
// stamped once, other hosts' deployments are left alone.
func TestStoreSetDeploymentStatuses(t *testing.T) {
	t.Parallel()
	for name, s := range storesUnderTest(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			for _, d := range []struct{ id, host string }{{"d1", "h1"}, {"d2", "h1"}, {"d3", "h2"}, {"r1", "h1"}, {"r2", "h1"}, {"r3", "h2"}} {
				if err := s.CreateDeployment(ctx, Deployment{ID: d.id, TenantID: "tn", Workload: "w-" + d.id, HostID: d.host, Epoch: 1,
					Namespaces: []ClassConfig{{Class: "A"}}, Bundle: []byte{1}, CreatedAt: 100}); err != nil {
					t.Fatal(err)
				}
			}
			row := func(id string) (status, errText string, activeAt int64) {
				if err := s.db.QueryRowContext(ctx, s.q("SELECT host_status, host_error, active_at FROM deployments WHERE id=?"), id).Scan(&status, &errText, &activeAt); err != nil {
					t.Fatal(err)
				}
				return
			}
			// The same sequence, batched for d*, one by one for r*.
			steps := []struct {
				now int64
				sts []DeploymentStatus
			}{
				{1000, []DeploymentStatus{{DeploymentID: "d1", Status: "active"}, {DeploymentID: "d2", Status: "failed", Error: "boom"}, {DeploymentID: "d3", Status: "active"}}},
				{2000, []DeploymentStatus{{DeploymentID: "d1", Status: "active"}}},
				{3000, []DeploymentStatus{{DeploymentID: "d1", Status: "crashloop", Error: "x"}, {DeploymentID: "d2", Status: "active"}}},
				{4000, []DeploymentStatus{{DeploymentID: "d1", Status: "active"}}},
				{5000, nil},
			}
			for _, st := range steps {
				if err := s.SetDeploymentStatuses(ctx, "h1", st.sts, st.now); err != nil {
					t.Fatal(err)
				}
				for _, d := range st.sts {
					id := "r" + d.DeploymentID[1:]
					if err := s.SetDeploymentStatus(ctx, id, "h1", d.Status, d.Error); err != nil {
						t.Fatal(err)
					}
					if d.Status == "active" {
						if err := s.MarkDeploymentActive(ctx, id, "h1", st.now); err != nil {
							t.Fatal(err)
						}
					}
				}
				for _, pair := range [][2]string{{"d1", "r1"}, {"d2", "r2"}, {"d3", "r3"}} {
					bs, be, ba := row(pair[0])
					rs, re, ra := row(pair[1])
					if bs != rs || be != re || ba != ra {
						t.Fatalf("after %d: %s = (%q, %q, %d), reference %s = (%q, %q, %d)", st.now, pair[0], bs, be, ba, pair[1], rs, re, ra)
					}
				}
			}
			if st, _, at := row("d1"); st != "active" || at != 1000 {
				t.Fatalf("d1: %s active at %d, want active at 1000 (stamped once)", st, at)
			}
			if st, e, at := row("d2"); st != "active" || e != "" || at != 3000 {
				t.Fatalf("d2: %s %q at %d", st, e, at)
			}
			if st, _, at := row("d3"); st != "" || at != 0 {
				t.Fatalf("d3 is h2's and was written: %s at %d", st, at)
			}
		})
	}
}

// TestStoreHostByNodeID (#898): the host registered with a tailnet node,
// the newest registration when a node registered again.
func TestStoreHostByNodeID(t *testing.T) {
	t.Parallel()
	for name, s := range storesUnderTest(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			if _, err := s.HostByNodeID(ctx, "n1"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("no host: %v", err)
			}
			for _, h := range []Host{{ID: "h1", NodeID: "n1", CreatedAt: 1, LastSeen: 1}, {ID: "h2", NodeID: "n2", CreatedAt: 2, LastSeen: 2}} {
				if err := s.UpsertHost(ctx, h); err != nil {
					t.Fatal(err)
				}
			}
			if h, err := s.HostByNodeID(ctx, "n1"); err != nil || h.ID != "h1" {
				t.Fatalf("n1: %+v %v", h, err)
			}
			// The node registers again as h3: the newest registration wins
			// (TailnetHandler's scan kept the last in created_at order).
			if err := s.UpsertHost(ctx, Host{ID: "h3", NodeID: "n1", CreatedAt: 3, LastSeen: 3}); err != nil {
				t.Fatal(err)
			}
			if h, err := s.HostByNodeID(ctx, "n1"); err != nil || h.ID != "h3" {
				t.Fatalf("n1 re-registered: %+v %v", h, err)
			}
			if h, err := s.HostByNodeID(ctx, "n2"); err != nil || h.ID != "h2" {
				t.Fatalf("n2: %+v %v", h, err)
			}
		})
	}
}
