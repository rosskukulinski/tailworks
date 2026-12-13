package mgmt

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/internal/features"
)

// TestPurgeWorkloadStorageAPI (issue #834): purging a stopped workload's
// DO storage queues it for every host that ran it, keeps the deployment
// history, is refused while the workload runs, is audited, is delivered
// until the host reports it, makes a deploy wait for the live host, and is
// dropped once the workload is deployed again.
func TestPurgeWorkloadStorageAPI(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newTestEnv(t)
	c, h1 := e.c, e.asHost("h1")
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 10, "tiers": []string{"process"}, "features": []string{features.DOStoragePurge}}, nil)
	deploy := func(workload string) DeployResponse {
		t.Helper()
		var dep DeployResponse
		c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn.TenantID, "workload": workload, "bundle": noConfigBundle(t),
			"namespaces": []ClassConfig{{Class: WorkloadNamespace, Tags: []string{"tag:ttest"}}, {Class: "A", Tags: []string{"tag:ttest"}}}}, &dep)
		return dep
	}
	purge := func(workload string) string {
		return "/v1/tenants/" + tn.TenantID + "/workloads/" + workload + "/storage?reason=disk+full"
	}
	var hb struct {
		PurgeDOStorage []workloadPurge `json:"purgeDOStorage"`
	}
	heartbeat := func(done ...workloadPurge) []workloadPurge {
		t.Helper()
		hb.PurgeDOStorage = nil
		if done == nil {
			done = []workloadPurge{} // the spec has no null
		}
		h1.ok("PUT", "/v1/hosts/h1/status", map[string]any{"liveNodes": 0, "leases": []any{}, "purgedDOStorage": done}, &hb)
		return hb.PurgeDOStorage
	}

	dep := deploy("demo")
	c.fail("DELETE", purge("demo"), nil, 409, "workload_running")
	c.fail("DELETE", purge("nope"), nil, 404, "unknown_workload")
	c.ok("DELETE", "/v1/deployments/"+dep.DeploymentID, nil, nil)

	var res WorkloadStoragePurged
	c.ok("DELETE", purge("demo"), nil, &res)
	if res.Workload != "demo" || fmt.Sprint(res.Hosts) != "[h1]" {
		t.Fatalf("purge: %+v", res)
	}
	// Only the storage: the deployment history stays.
	if ds, err := e.store.ListDeployments(ctx, DeploymentFilter{TenantID: tn.TenantID, Workload: "demo"}, Page{}); err != nil || len(ds) != 1 {
		t.Fatalf("deployments after the purge: %v %v", ds, err)
	}
	var recs []AuditRecord
	c.items("/v1/audit?tenant="+tn.TenantID+"&kind=workload_storage_purge", &recs)
	var detail struct {
		Workload string   `json:"workload"`
		Reason   string   `json:"reason"`
		Hosts    []string `json:"hosts"`
	}
	if len(recs) == 1 {
		json.Unmarshal(recs[0].Detail, &detail)
	}
	if len(recs) != 1 || detail.Workload != "demo" || detail.Reason != "disk full" || fmt.Sprint(detail.Hosts) != "[h1]" {
		t.Fatalf("workload_storage_purge audit: %v %s", len(recs), func() string {
			if len(recs) > 0 {
				return string(recs[0].Detail)
			}
			return ""
		}())
	}

	// Delivered until reported, then not any more.
	want := fmt.Sprint([]workloadPurge{{tn.TenantID, "demo"}})
	if got := heartbeat(); fmt.Sprint(got) != want {
		t.Fatalf("purgeDOStorage: %v", got)
	}
	if got := heartbeat(); fmt.Sprint(got) != want {
		t.Fatalf("purgeDOStorage, repeated: %v", got)
	}
	if got := heartbeat(workloadPurge{tn.TenantID, "demo"}); len(got) != 0 {
		t.Fatalf("purgeDOStorage after the report: %v", got)
	}

	// A deploy waits until the live host has done it.
	c.ok("DELETE", purge("demo"), nil, nil)
	acked := make(chan time.Time, 1)
	go func() {
		time.Sleep(500 * time.Millisecond)
		at := time.Now()
		e.store.AckDOStoragePurge(ctx, "h1", tn.TenantID, "demo")
		acked <- at
	}()
	dep = deploy("demo")
	if at := <-acked; time.Now().Before(at) {
		t.Fatal("the deploy didn't wait for the purge")
	}

	// A purge still pending once the workload is deployed again (a host
	// that isn't live: it doesn't hold the deploy up) is dropped.
	c.ok("DELETE", "/v1/deployments/"+dep.DeploymentID, nil, nil)
	if _, err := e.store.PurgeWorkloadStorage(ctx, tn.TenantID, "demo", time.Now().UnixMilli()-1); err != nil {
		t.Fatal(err)
	}
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 10, "tiers": []string{"process"}}, nil) // too old to purge: no wait
	deploy("demo")
	if got := heartbeat(); len(got) != 0 {
		t.Fatalf("purge of a redeployed workload delivered: %v", got)
	}
	if left, _ := e.store.PendingDOStoragePurges(ctx, tn.TenantID, "demo"); len(left) != 0 {
		t.Fatalf("dropped purge left: %v", left)
	}
}

// TestStaleDOStorageHeartbeat (issue #834): of the copies a host reports,
// mgmt names stale the ones whose lease another host has held since the
// copy's epoch, and keeps the last holder's (#577) and unknown ones.
func TestStaleDOStorageHeartbeat(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newTestEnv(t)
	h1 := e.asHost("h1")
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 10, "tiers": []string{"process"}}, nil)
	now := time.Now()
	take := func(name, holder string) Lease {
		t.Helper()
		l, err := e.store.AcquireLease(ctx, name, holder, time.Minute, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.store.ReleaseLease(ctx, name, holder, l.Epoch); err != nil {
			t.Fatal(err)
		}
		return l
	}
	for _, w := range []string{"moved", "kept", "elsewhere"} {
		host := "h1"
		if w == "elsewhere" {
			host = "h2" // never ran on h1: h1 learns nothing about it
		}
		if err := e.store.CreateDeployment(ctx, Deployment{ID: "d-" + w, TenantID: "tn", Workload: w, HostID: host, CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	take("tn/elsewhere", "h3")
	take("tn/elsewhere", "h2")
	moved := take("tn/moved", "h1") // epoch 1 on h1 ...
	take("tn/moved", "h2")          // ... then h2 from epoch 2
	kept := take("tn/kept", "h1")   // undeployed on h1: its copy is the one a redeploy resumes
	take("tn/kept", "h1")
	var hb struct {
		StaleDOStorage []doStorageCopy `json:"staleDOStorage"`
	}
	h1.ok("PUT", "/v1/hosts/h1/status", map[string]any{"liveNodes": 0, "leases": []any{}, "doStorage": []doStorageCopy{
		{"tn", "kept", kept.Epoch},
		{"tn", "moved", moved.Epoch},
		{"tn", "never-leased", 3},
		{"tn", "elsewhere", 1},
	}}, &hb)
	if fmt.Sprint(hb.StaleDOStorage) != fmt.Sprint([]doStorageCopy{{"tn", "moved", moved.Epoch}}) {
		t.Fatalf("staleDOStorage: %v", hb.StaleDOStorage)
	}
}

func TestDOStorageCopyStale(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		l     doStorageLease
		epoch int64
		want  bool
	}{
		{doStorageLease{LastHolder: "h2", Since: 5}, 4, true},               // moved to h2 after the copy
		{doStorageLease{Holder: "h2", LastHolder: "h2", Since: 5}, 4, true}, // held by h2 now
		{doStorageLease{LastHolder: "h2", Since: 5}, 5, false},              // not after the copy (can't happen, kept)
		{doStorageLease{LastHolder: "h1", Since: 1}, 4, false},              // undeployed here (#577)
		{doStorageLease{LastHolder: "h1", Since: 7}, 4, false},              // back here: prepareDOStorage's call
		{doStorageLease{LastHolder: "h2", Since: 0}, 4, false},              // since not known
		{doStorageLease{}, 4, false},                                        // no holder known
		{doStorageLease{LastHolder: "h2", Since: 5}, 0, false},              // epoch not known
	} {
		if got := doStorageCopyStale(c.l, "h1", c.epoch); got != c.want {
			t.Errorf("doStorageCopyStale(%+v, h1, %d) = %v, want %v", c.l, c.epoch, got, c.want)
		}
	}
}

// TestDOStoragePurgeStore exercises the do_storage_purges table and the
// lease read (SQLite here, Postgres under make test-pg).
func TestDOStoragePurgeStore(t *testing.T) {
	t.Parallel()
	forEachStore(t, func(t *testing.T, st *SQLStore) {
		ctx := context.Background()
		if _, err := st.PurgeWorkloadStorage(ctx, "t1", "a", 1); err != ErrNotFound {
			t.Fatalf("purge of an unknown workload: %v", err)
		}
		for _, p := range []struct{ h, t, w string }{{"h1", "t1", "a"}, {"h2", "t1", "a"}, {"h1", "t1", "b"}} {
			if _, err := st.db.ExecContext(ctx, st.q("INSERT INTO do_storage_purges (host_id, tenant_id, workload, created_at) VALUES (?,?,?,?)"), p.h, p.t, p.w, 5); err != nil {
				t.Fatal(err)
			}
		}
		got, err := st.DOStoragePurges(ctx, "h1")
		if err != nil || fmt.Sprint(got) != fmt.Sprint([]doStoragePurgeRow{{"t1", "a", 5}, {"t1", "b", 5}}) {
			t.Fatalf("DOStoragePurges: %v %v", got, err)
		}
		if hs, err := st.PendingDOStoragePurges(ctx, "t1", "a"); err != nil || fmt.Sprint(hs) != "[h1 h2]" {
			t.Fatalf("PendingDOStoragePurges: %v %v", hs, err)
		}
		if ok, err := st.AckDOStoragePurge(ctx, "h1", "t1", "a"); err != nil || !ok {
			t.Fatalf("ack: %v %v", ok, err)
		}
		if ok, _ := st.AckDOStoragePurge(ctx, "h1", "t1", "a"); ok {
			t.Fatal("second ack reported pending")
		}
		if since, err := st.DeployedSince(ctx, "t1", "a", 0); err != nil || since {
			t.Fatalf("DeployedSince: %v %v", since, err)
		}
		now := time.Now()
		l, err := st.AcquireLease(ctx, "t1/a", "h1", time.Minute, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.ReleaseLease(ctx, "t1/a", "h1", l.Epoch); err != nil {
			t.Fatal(err)
		}
		if err := st.CreateDeployment(ctx, Deployment{ID: "d1", TenantID: "t1", Workload: "a", HostID: "h1", CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
		if ls, err := st.DOStorageLeases(ctx, "h2", []string{"t1/a"}); err != nil || len(ls) != 0 {
			t.Fatalf("DOStorageLeases of a workload that never ran on the host: %+v %v", ls, err)
		}
		ls, err := st.DOStorageLeases(ctx, "h1", []string{"t1/a", "t1/none"})
		if err != nil || len(ls) != 1 || ls["t1/a"] != (doStorageLease{LastHolder: "h1", Since: l.Since}) {
			t.Fatalf("DOStorageLeases: %+v %v", ls, err)
		}
	})
}
