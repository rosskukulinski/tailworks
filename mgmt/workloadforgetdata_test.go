package mgmt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

// forgetDataAudit lists the names of the kind's audit records whose reason
// is "workload forgotten".
func forgetDataAudit(t *testing.T, e *testEnv, tenant, kind, field string) []string {
	t.Helper()
	recs, err := e.store.ListAudit(context.Background(), AuditFilter{TenantID: tenant, Kinds: []string{kind}})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range recs {
		var d map[string]any
		json.Unmarshal(r.Detail, &d)
		if d["reason"] == "workload forgotten" {
			out = append(out, fmt.Sprint(d[field]))
		}
	}
	slices.Sort(out)
	return out
}

// TestForgetWorkloadDataAPI (#840 follow-up): forgetting a workload also
// deletes its stores (rows, journal, data key), the queues only it declared
// (rows, messages, data key), its secrets and its volume key; a queue
// another workload declares stays; only the audit remembers them; and a
// fresh deploy of the name starts empty.
func TestForgetWorkloadDataAPI(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	q := newQueueEnv(t) // tenant, host h1, workload support declaring jobs, fragile, pulled (+ jobs-dlq)
	e, c := q.e, q.e.c
	tn := q.tenant
	// other produces to fragile: that queue is shared and stays.
	other := makeBundle(t, map[string]string{"tailworks.jsonc": testTwJSONC, "dist/index.js": "export default {}",
		"wrangler.jsonc": `{"queues":{"producers":[{"binding":"F","queue":"fragile"}]}}`})
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": "other", "bundle": other}, nil)

	// Data: two stores with entries, messages on two queues, two secrets, a volume key.
	base := "/v1/tenants/" + tn + "/workloads/support"
	var st StoreInfo
	c.ok("PUT", base+"/stores/kv/sessions", nil, &st)
	var r StoreAppendResult
	c.ok("POST", base+"/stores/kv/sessions/journal", map[string]any{"after": 0, "incarnation": st.Incarnation, "entries": []any{entry("a", storeValue)}}, &r)
	var d1 StoreInfo
	c.ok("PUT", base+"/stores/d1/db", nil, &d1)
	for _, name := range []string{"jobs", "fragile"} {
		c.ok("POST", q.path(name, "/messages", 0), map[string]any{"messages": []any{qmsg(queueSecret, "text")}}, nil)
	}
	var jobs QueueInfo
	c.ok("GET", q.path("jobs", "", 0), nil, &jobs)
	for _, n := range []string{"API_KEY", "DB_URL"} {
		c.ok("PUT", base+"/secrets/"+n, map[string]string{"value": secretValue}, nil)
	}
	if err := e.m.custody.Put(ctx, volumeKeyName(tn, "support"), make([]byte, 32)); err != nil {
		t.Fatal(err)
	}

	var deps []DeploymentView
	c.items("/v1/deployments?latest=true&tenant="+tn+"&workload=support", &deps)
	c.ok("DELETE", "/v1/deployments/"+deps[0].DeploymentID, nil, nil)
	var res WorkloadForgotten
	c.ok("DELETE", base, nil, &res)
	if res.Stores != 2 || res.Queues != 1 || res.Secrets != 2 {
		t.Fatalf("forget: %+v", res)
	}

	// Stores: rows, journal and keys gone.
	var stores []StoreInfo
	c.items(base+"/stores", &stores)
	if len(stores) != 0 {
		t.Fatalf("stores left: %+v", stores)
	}
	for _, inc := range []string{st.Incarnation, d1.Incarnation} {
		if _, err := e.m.custody.Get(ctx, storeKeyCustodyName(tn, inc)); err == nil {
			t.Fatalf("store key %s still in custody", inc)
		}
		if rows, _, err := e.store.ReadStore(ctx, inc, 0, 100, 1<<20); err != nil || len(rows) != 0 {
			t.Fatalf("journal of %s left: %d %v", inc, len(rows), err)
		}
	}
	// Queues: jobs (only support's) gone with its messages and key;
	// fragile (other's too) kept with its message.
	c.fail("GET", q.path("jobs", "", 0), nil, 404, "unknown_queue")
	if _, err := e.m.custody.Get(ctx, queueKeyCustodyName(tn, jobs.Incarnation)); err == nil {
		t.Fatal("queue key still in custody")
	}
	if rows, err := e.store.PeekQueue(ctx, jobs.Incarnation, 10); err != nil || len(rows) != 0 {
		t.Fatalf("queue messages left: %d %v", len(rows), err)
	}
	var fragile QueueInfo
	c.ok("GET", q.path("fragile", "", 0), nil, &fragile)
	if fragile.Backlog != 1 {
		t.Fatalf("shared queue: %+v", fragile)
	}
	// Secrets and volume key gone.
	var secrets []SecretMeta
	c.items(base+"/secrets", &secrets)
	if len(secrets) != 0 {
		t.Fatalf("secrets left: %+v", secrets)
	}
	for _, n := range []string{secretsCustodyName(tn, "support"), volumeKeyName(tn, "support")} {
		if _, err := e.m.custody.Get(ctx, n); err == nil {
			t.Fatalf("%s still in custody", n)
		}
	}
	// Audited: the forget with its counts, and each item under its own kind.
	if got := forgetDataAudit(t, e, tn, "store_delete", "name"); fmt.Sprint(got) != "[db sessions]" {
		t.Fatalf("store_delete audit: %v", got)
	}
	if got := forgetDataAudit(t, e, tn, "queue_delete", "queue"); fmt.Sprint(got) != "[jobs]" {
		t.Fatalf("queue_delete audit: %v", got)
	}
	if got := forgetDataAudit(t, e, tn, "secret_delete", "name"); fmt.Sprint(got) != "[API_KEY DB_URL]" {
		t.Fatalf("secret_delete audit: %v", got)
	}
	recs, _ := e.store.ListAudit(ctx, AuditFilter{TenantID: tn, Kinds: []string{"workload_forget"}})
	var detail struct{ Stores, Queues, Secrets int64 }
	if len(recs) != 1 || json.Unmarshal(recs[0].Detail, &detail) != nil || detail.Stores != 2 || detail.Queues != 1 || detail.Secrets != 2 {
		t.Fatalf("workload_forget audit: %+v", recs)
	}
	// Nothing sealed is readable anywhere mgmt keeps things.
	assertNoValue(t, e, storeValue)

	// A fresh deploy of the name starts empty.
	bundle := makeBundle(t, map[string]string{"tailworks.jsonc": testTwJSONC, "wrangler.jsonc": queueWrangler, "dist/index.js": "export default {}"})
	var dep DeployResponse
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": "support", "bundle": bundle}, &dep)
	c.items(base+"/stores", &stores)
	c.items(base+"/secrets", &secrets)
	if len(stores) != 0 || len(secrets) != 0 {
		t.Fatalf("after redeploy: stores %+v secrets %+v", stores, secrets)
	}
	var p StoreJournalPage
	c.ok("GET", base+"/stores/kv/sessions/journal", nil, &p)
	if p.Incarnation != "" || p.Head != 0 || len(p.Entries) != 0 {
		t.Fatalf("journal after redeploy: %v", p)
	}
}

// TestForgetWorkloadReplicaDataAPI: a replica group's stores and secrets are
// the base workload's. The base isn't forgotten while a replica runs;
// forgetting a replica (by name) keeps them; forgetting the base deletes
// them.
func TestForgetWorkloadReplicaDataAPI(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newTestEnv(t)
	e.ts.policy = svcPolicy
	tn := v1Tenant(t, e, "ttest.ts.net", nil)
	v1Host(t, e, "h1")
	v1Host(t, e, "h2")
	c := e.c
	b := base64.StdEncoding.EncodeToString(makeBundle(t, map[string]string{"tailworks.jsonc": `{ "replicas": 2, "tailnet": { "tags": ["tag:tw-web"], "service": true } }`, "dist/index.js": "export default {}"}))
	var dep DeploymentView
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": "web", "bundle": b}, &dep)
	if len(dep.Replicas) != 2 {
		t.Fatalf("replicas: %+v", dep.Replicas)
	}
	base := "/v1/tenants/" + tn + "/workloads/web"
	var st StoreInfo
	c.ok("PUT", base+"/stores/kv/cache", nil, &st)
	c.ok("PUT", base+"/secrets/API_KEY", map[string]string{"value": secretValue}, nil)
	// Through the replica's name, the store is the group's.
	var viaReplica StoreInfo
	c.ok("GET", "/v1/tenants/"+tn+"/workloads/web--r2/stores/kv/cache", nil, &viaReplica)
	if viaReplica.Workload != "web" || viaReplica.Incarnation != st.Incarnation {
		t.Fatalf("replica's store: %+v", viaReplica)
	}

	// The base stopped while its replica runs: refused, nothing deleted.
	d, err := e.store.GetDeployment(ctx, dep.Replicas[0].DeploymentID)
	if err != nil {
		t.Fatal(err)
	}
	if l, err := e.store.GetLease(ctx, LeaseName(tn, "web")); err == nil {
		e.store.ReleaseLease(ctx, l.Name, l.Holder, l.Epoch)
	}
	if err := e.store.StopDeployment(ctx, d.ID, e.m.now()); err != nil {
		t.Fatal(err)
	}
	c.fail("DELETE", base, nil, 409, "workload_running")
	if _, err := e.m.custody.Get(ctx, secretsCustodyName(tn, "web")); err != nil {
		t.Fatalf("a refused forget deleted the secrets: %v", err)
	}

	// The replica undeployed and forgotten by name: the group's data stays.
	c.ok("DELETE", "/v1/deployments/"+dep.Replicas[1].DeploymentID, nil, nil)
	var res WorkloadForgotten
	c.ok("DELETE", "/v1/tenants/"+tn+"/workloads/web--r2", nil, &res)
	if res.Stores != 0 || res.Secrets != 0 || res.Queues != 0 {
		t.Fatalf("replica forget: %+v", res)
	}
	var got StoreInfo
	c.ok("GET", base+"/stores/kv/cache", nil, &got)
	if _, err := e.m.custody.Get(ctx, storeKeyCustodyName(tn, st.Incarnation)); err != nil {
		t.Fatalf("group store key gone after forgetting a replica: %v", err)
	}
	if _, err := e.m.custody.Get(ctx, secretsCustodyName(tn, "web")); err != nil {
		t.Fatalf("group secrets gone after forgetting a replica: %v", err)
	}

	// The base forgotten: its stores and secrets go.
	c.ok("DELETE", base, nil, &res)
	if res.Stores != 1 || res.Secrets != 1 {
		t.Fatalf("base forget: %+v", res)
	}
	c.fail("GET", base+"/stores/kv/cache", nil, 404, "unknown_store")
	if _, err := e.m.custody.Get(ctx, secretsCustodyName(tn, "web")); err == nil {
		t.Fatal("group secrets left after forgetting the base")
	}
}

// TestWorkloadDataStore exercises the store side of a forget's data
// (SQLite here, Postgres under make test-pg): a workload's stores, a
// rebuild's entries, and only the named queues go, in the forget's
// transaction.
func TestWorkloadDataStore(t *testing.T) {
	t.Parallel()
	forEachStore(t, func(t *testing.T, st *SQLStore) {
		ctx := context.Background()
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := st.db.ExecContext(ctx, st.q(q), args...); err != nil {
				t.Fatal(err)
			}
		}
		for _, s := range []struct{ w, kind, name, inc string }{{"a", "kv", "x", "si_a1"}, {"a", "d1", "y", "si_a2"}, {"b", "kv", "x", "si_b1"}} {
			if _, err := st.CreateStore(ctx, StoreInfo{TenantID: "t1", Workload: s.w, Kind: s.kind, Name: s.name, Incarnation: s.inc, CreatedAt: 1, UpdatedAt: 1}); err != nil {
				t.Fatal(err)
			}
		}
		exec("UPDATE stores SET rejournal_inc=? WHERE workload=? AND name=?", "si_a3", "a", "y")
		for _, e := range []struct {
			inc string
			seq int
		}{{"si_a1", 1}, {"si_a2", 1}, {"si_a3", 1}, {"si_b1", 1}} {
			exec("INSERT INTO store_entries (incarnation, seq, ckey, size, data) VALUES (?,?,?,?,?)", e.inc, e.seq, "", 1, []byte("x"))
		}
		for _, q := range []struct{ name, inc string }{{"q1", "qi_1"}, {"q2", "qi_2"}} {
			if _, err := st.CreateQueue(ctx, QueueInfo{TenantID: "t1", Name: q.name, Incarnation: q.inc, CreatedAt: 1, UpdatedAt: 1}); err != nil {
				t.Fatal(err)
			}
			exec("INSERT INTO queue_messages (incarnation, id, seq, content_type, size, body, attempts, sent_at, visible_at) VALUES (?,?,?,?,?,?,?,?,?)",
				q.inc, "m1", 1, "text", 1, []byte("x"), 0, 1, 1)
		}
		incs, err := st.WorkloadDataIncs(ctx, "t1", "a", []string{"q1", "nope"})
		if err != nil || fmt.Sprint(incs) != "{[si_a1 si_a2 si_a3] [qi_1]}" {
			t.Fatalf("WorkloadDataIncs: %v %v", incs, err)
		}
		exec("INSERT INTO deployments (id, tenant_id, workload, host_id, namespaces, max_live, max_depth, epoch, created_at) VALUES (?,?,?,?,?,?,?,?,?)",
			"d1", "t1", "a", "h1", "[]", 1, 1, 1, 1)
		exec("UPDATE deployments SET stopped_at=1 WHERE id='d1'")
		gone, err := st.ForgetWorkload(ctx, workloadForget{TenantID: "t1", Workload: "a", Queues: []string{"q1"}, Now: 2})
		if err != nil {
			t.Fatal(err)
		}
		if gone.Counts["stores"] != 2 || gone.Counts["storeEntries"] != 3 || gone.Counts["queues"] != 1 || gone.Counts["queueMessages"] != 1 ||
			fmt.Sprint(gone.Stores) != "[d1/y kv/x]" || fmt.Sprint(gone.Queues) != "[q1]" {
			t.Fatalf("forget: %+v", gone)
		}
		var n int
		st.db.QueryRowContext(ctx, st.q("SELECT COUNT(*) FROM store_entries")).Scan(&n)
		if n != 1 {
			t.Fatalf("store entries left: %d, want b's 1", n)
		}
		if _, err := st.GetStore(ctx, "t1", "b", "kv", "x"); err != nil {
			t.Fatalf("another workload's store: %v", err)
		}
		if _, err := st.GetQueue(ctx, "t1", "q2"); err != nil {
			t.Fatalf("an unnamed queue: %v", err)
		}
		st.db.QueryRowContext(ctx, st.q("SELECT COUNT(*) FROM queue_messages")).Scan(&n)
		if n != 1 {
			t.Fatalf("queue messages left: %d, want q2's 1", n)
		}
	})
}
