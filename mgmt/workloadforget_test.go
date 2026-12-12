package mgmt

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/internal/features"
)

// TestForgetWorkloadAPI (issue #840): deploy, kill an object, undeploy, then
// forget. The workload's deployments and dead objects go, the name deploys
// fresh, the audit records the forget and one purge per object, and every
// host that ran it is told to purge it until it reports it done.
func TestForgetWorkloadAPI(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newTestEnv(t)
	c, h1 := e.c, e.asHost("h1")
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 10, "tiers": []string{"process"}, "features": []string{features.WorkloadPurge}}, nil)
	deploy := func(workload string) DeployResponse {
		t.Helper()
		var dep DeployResponse
		c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn.TenantID, "workload": workload, "bundle": noConfigBundle(t),
			"namespaces": []ClassConfig{{Class: WorkloadNamespace, Tags: []string{"tag:ttest"}}, {Class: "A", Tags: []string{"tag:ttest"}}}}, &dep)
		return dep
	}
	create := func(workload, ns, name string) CreateObjectResponse {
		t.Helper()
		var r CreateObjectResponse
		body := map[string]any{"tenantID": tn.TenantID, "workload": workload, "namespace": ns, "objectName": name}
		if st := h1.okStatus("POST", "/v1/objects", body, &r); st != 202 {
			t.Fatalf("create %s %s/%s: %d", workload, ns, name, st)
		}
		return r
	}
	forget := func(workload string) string {
		return "/v1/tenants/" + tn.TenantID + "/workloads/" + workload + "?reason=done+with+it"
	}

	dep := deploy("demo")
	wl := create("demo", WorkloadNamespace, "demo")
	h1.ok("PATCH", "/v1/objects/"+wl.ObjectID, map[string]any{"status": "ready", "epoch": dep.Epoch, "stableNodeID": "nWL", "magicDNS": "demo.t.ts.net"}, nil)
	room := create("demo", "A", "room")
	c.ok("DELETE", "/v1/objects/"+room.ObjectID+killQuery(false, "prompt injection"), nil, nil)
	dep = deploy("demo") // a second deployment record
	deploy("other")

	// Running: refused. Unknown: 404.
	c.fail("DELETE", forget("demo"), nil, 409, "workload_running")
	c.fail("DELETE", forget("nope"), nil, 404, "unknown_workload")

	c.ok("DELETE", "/v1/deployments/"+dep.DeploymentID, nil, nil)
	var res WorkloadForgotten
	c.ok("DELETE", forget("demo"), nil, &res)
	if res.Workload != "demo" || res.Deployments != 2 || res.Objects != 2 || fmt.Sprint(res.Hosts) != "[h1]" {
		t.Fatalf("forget: %+v", res)
	}
	// Forgotten: no deployment, no object, not in the latest list.
	if ds, err := e.store.ListDeployments(ctx, DeploymentFilter{TenantID: tn.TenantID, Workload: "demo"}, Page{}); err != nil || len(ds) != 0 {
		t.Fatalf("deployments left: %v %v", ds, err)
	}
	if os, err := e.store.ListObjects(ctx, ObjectFilter{TenantID: tn.TenantID, Workload: "demo"}); err != nil || len(os) != 0 {
		t.Fatalf("objects left: %v %v", os, err)
	}
	latest, _ := e.store.LatestDeployments(ctx, tn.TenantID)
	for _, d := range latest {
		if d.Workload == "demo" {
			t.Fatalf("demo still listed: %+v", d)
		}
	}
	if revs, _ := e.store.Revocations(ctx, "h1", time.Time{}); slices.Contains(revs, room.ObjectID) {
		t.Fatalf("revocation left: %v", revs)
	}
	// Again: nothing left to forget.
	c.fail("DELETE", forget("demo"), nil, 404, "unknown_workload")

	// Audited: once for the workload, once per object.
	var recs []AuditRecord
	c.items("/v1/audit?tenant="+tn.TenantID+"&kind=workload_forget", &recs)
	if len(recs) != 1 {
		t.Fatalf("workload_forget audit: %d", len(recs))
	}
	var detail struct {
		Workload    string `json:"workload"`
		Reason      string `json:"reason"`
		Deployments int64  `json:"deployments"`
		Objects     int64  `json:"objects"`
	}
	json.Unmarshal(recs[0].Detail, &detail)
	if detail.Workload != "demo" || detail.Reason != "done with it" || detail.Deployments != 2 || detail.Objects != 2 {
		t.Fatalf("workload_forget detail: %s", recs[0].Detail)
	}
	recs = nil
	c.items("/v1/audit?tenant="+tn.TenantID+"&kind=purge", &recs)
	var purged []string
	for _, r := range recs {
		var d struct{ Reason string }
		json.Unmarshal(r.Detail, &d)
		if d.Reason == "workload forgotten" {
			purged = append(purged, r.ObjectID)
		}
	}
	slices.Sort(purged)
	want := []string{wl.ObjectID, room.ObjectID}
	slices.Sort(want)
	if fmt.Sprint(purged) != fmt.Sprint(want) {
		t.Fatalf("purge audit %v, want %v", purged, want)
	}

	// The host is told to purge it until it reports it done.
	var hb struct {
		PurgeWorkloads []workloadPurge `json:"purgeWorkloads"`
	}
	h1.ok("PUT", "/v1/hosts/h1/status", map[string]any{"liveNodes": 0, "leases": []any{}}, &hb)
	if fmt.Sprint(hb.PurgeWorkloads) != fmt.Sprint([]workloadPurge{{tn.TenantID, "demo"}}) {
		t.Fatalf("purgeWorkloads: %v", hb.PurgeWorkloads)
	}
	hb.PurgeWorkloads = nil
	h1.ok("PUT", "/v1/hosts/h1/status", map[string]any{"liveNodes": 0, "leases": []any{},
		"purgedWorkloads": []workloadPurge{{tn.TenantID, "demo"}}}, &hb)
	if len(hb.PurgeWorkloads) != 0 {
		t.Fatalf("purgeWorkloads after the report: %v", hb.PurgeWorkloads)
	}

	// The name deploys fresh: a new entry node, not the killed one.
	dep2 := deploy("demo")
	wl2 := create("demo", WorkloadNamespace, "demo")
	if wl2.Status == StatusKilled {
		t.Fatalf("entry node after forget: %+v", wl2)
	}
	create("demo", "A", "room")
	var ds []DeploymentView
	c.items("/v1/deployments?tenant="+tn.TenantID+"&workload=demo", &ds)
	if len(ds) != 1 || ds[0].DeploymentID != dep2.DeploymentID {
		t.Fatalf("deployments after redeploy: %+v", ds)
	}

	// A purge still pending once the name is deployed again is dropped, not
	// delivered: the data under the name is the new deployment's.
	if _, err := e.store.db.ExecContext(ctx, e.store.q("INSERT INTO workload_purges (host_id, tenant_id, workload, created_at) VALUES (?,?,?,?)"),
		"h1", tn.TenantID, "demo", 1); err != nil {
		t.Fatal(err)
	}
	h1.ok("PUT", "/v1/hosts/h1/status", map[string]any{"liveNodes": 0, "leases": []any{}}, &hb)
	if len(hb.PurgeWorkloads) != 0 {
		t.Fatalf("purge of a redeployed workload delivered: %v", hb.PurgeWorkloads)
	}
	if left, _ := e.store.PendingWorkloadPurges(ctx, tn.TenantID, "demo"); len(left) != 0 {
		t.Fatalf("dropped purge left: %v", left)
	}

	// A deploy of a just-forgotten name waits until the live host has
	// purged the old storage (it acks 500 ms later here; the lower bound is
	// the behaviour under test, the deploy has no upper one but the 20 s cap).
	c.ok("DELETE", "/v1/deployments/"+dep2.DeploymentID, nil, nil)
	c.ok("DELETE", forget("demo"), nil, nil)
	acked := make(chan time.Time, 1)
	go func() {
		time.Sleep(500 * time.Millisecond)
		at := time.Now() // before the ack, so a deploy that waited for it returns after
		e.store.AckWorkloadPurge(ctx, "h1", tn.TenantID, "demo")
		acked <- at
	}()
	deploy("demo")
	deployed := time.Now()
	if at := <-acked; deployed.Before(at) {
		t.Fatal("the deploy didn't wait for the purge")
	}

	// A purge pending on a host that isn't live doesn't hold a deploy up.
	if _, err := e.store.db.ExecContext(ctx, e.store.q("INSERT INTO workload_purges (host_id, tenant_id, workload, created_at) VALUES (?,?,?,?)"),
		"gone-host", tn.TenantID, "other", 1); err != nil {
		t.Fatal(err)
	}
	deploy("other")
}

// TestWorkloadPurgeStore exercises the workload_purges table (SQLite here,
// Postgres under make test-pg).
func TestWorkloadPurgeStore(t *testing.T) {
	t.Parallel()
	forEachStore(t, func(t *testing.T, st *SQLStore) {
		ctx := context.Background()
		for _, p := range []struct{ h, t, w string }{{"h1", "t1", "a"}, {"h2", "t1", "a"}, {"h1", "t1", "b"}} {
			if _, err := st.db.ExecContext(ctx, st.q("INSERT INTO workload_purges (host_id, tenant_id, workload, created_at) VALUES (?,?,?,?)"), p.h, p.t, p.w, 1); err != nil {
				t.Fatal(err)
			}
		}
		got, err := st.WorkloadPurges(ctx, "h1")
		if err != nil || fmt.Sprint(got) != fmt.Sprint([]workloadPurge{{"t1", "a"}, {"t1", "b"}}) {
			t.Fatalf("WorkloadPurges: %v %v", got, err)
		}
		if hs, err := st.PendingWorkloadPurges(ctx, "t1", "a"); err != nil || fmt.Sprint(hs) != "[h1 h2]" {
			t.Fatalf("PendingWorkloadPurges: %v %v", hs, err)
		}
		if ok, err := st.AckWorkloadPurge(ctx, "h1", "t1", "a"); err != nil || !ok {
			t.Fatalf("ack: %v %v", ok, err)
		}
		if ok, _ := st.AckWorkloadPurge(ctx, "h1", "t1", "a"); ok {
			t.Fatal("second ack reported pending")
		}
		if hs, _ := st.PendingWorkloadPurges(ctx, "t1", "a"); fmt.Sprint(hs) != "[h2]" {
			t.Fatalf("after ack: %v", hs)
		}
		// Without deployments there is nothing to forget.
		if _, err := st.ForgetWorkload(ctx, workloadForget{TenantID: "t1", Workload: "a", Now: 1}); err != ErrNotFound {
			t.Fatalf("forget of an unknown workload: %v", err)
		}
		if has, err := st.HasDeployments(ctx, "t1", "a"); err != nil || has {
			t.Fatalf("HasDeployments: %v %v", has, err)
		}
	})
}
