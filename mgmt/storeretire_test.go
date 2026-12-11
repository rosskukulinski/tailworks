package mgmt

import (
	"context"
	"fmt"
	"testing"
)

func (s *storeEnv) storePath(kind, name, op string, epoch int64) string {
	p := "/v1/tenants/" + s.tenant + "/workloads/support/stores/" + kind + "/" + name
	if op != "" {
		p += "/" + op
	}
	if epoch > 0 {
		p += fmt.Sprintf("?epoch=%d", epoch)
	}
	return p
}

// TestStoreRetire (ADR-060 I.11, I.12): the lease holder retires a KV
// store's journal at its head; afterwards mgmt refuses every append and
// read of it, to hosts and admins alike, so the frozen journal is never
// replayed; the retire is conditional, fenced, idempotent and audited once.
func TestStoreRetire(t *testing.T) {
	t.Parallel()
	s := newStoreEnv(t)
	h1, c := s.e.asHost("h1"), s.e.c

	var r StoreAppendResult
	h1.ok("POST", s.journal(s.epoch, ""), map[string]any{"after": 0, "entries": []any{entry("a", storeValue), entry("b", "b1")}}, &r)
	inc := r.Incarnation
	retire := s.storePath("kv", "sessions", "retire", s.epoch)

	// Conditional and fenced.
	h1.fail("POST", retire, map[string]any{"after": 1, "incarnation": inc}, 409, "store_conflict")
	h1.fail("POST", retire, map[string]any{"after": 2, "incarnation": "si_other"}, 409, "store_conflict")
	h1.fail("POST", s.storePath("kv", "sessions", "retire", s.epoch+1), map[string]any{"after": 2, "incarnation": inc}, 409, "lease_lost")
	h1.fail("POST", s.storePath("kv", "sessions", "retire", 0), map[string]any{"after": 2, "incarnation": inc}, 400, "bad_request")
	h1.fail("POST", s.storePath("kv", "nosuch", "retire", s.epoch), map[string]any{"after": 0, "incarnation": "si_x"}, 404, "unknown_store")

	var st StoreInfo
	h1.ok("POST", retire, map[string]any{"after": 2, "incarnation": inc}, &st)
	if st.Retired == nil || st.Retired.Seq != 2 || st.Retired.Host != "h1" || st.Retired.At == 0 {
		t.Fatalf("retire: %+v (retired %+v)", st, st.Retired)
	}
	// A retry (the object crashed before it switched) is a no-op.
	h1.ok("POST", retire, map[string]any{"after": 2, "incarnation": inc}, &st)
	// The journal is frozen: no appends, no reads, for the host or an admin.
	h1.fail("POST", s.journal(s.epoch, ""), map[string]any{"after": 2, "incarnation": inc, "entries": []any{entry("a", "x")}}, 409, "store_replicated")
	h1.fail("POST", s.journal(s.epoch, ""), map[string]any{"after": 0, "entries": []any{entry("a", "x")}}, 409, "store_replicated")
	h1.fail("GET", s.journal(s.epoch, ""), nil, 409, "store_replicated")
	c.fail("GET", s.journal(0, ""), nil, 409, "store_replicated")
	// A retire at another head now gets store_replicated, not a conflict
	// to retry.
	h1.fail("POST", retire, map[string]any{"after": 0, "incarnation": inc}, 409, "store_replicated")

	// The store's metadata says so.
	var got StoreInfo
	c.ok("GET", s.storePath("kv", "sessions", "", 0), nil, &got)
	if got.Retired == nil || got.Retired.Seq != 2 {
		t.Fatalf("GET store: retired %+v", got.Retired)
	}

	// Audited once (the retry wasn't).
	recs, err := s.e.m.store.ListAudit(context.Background(), AuditFilter{TenantID: s.tenant, Kinds: []string{"store_retire"}})
	if err != nil || len(recs) != 1 {
		t.Fatalf("store_retire audit records: %d %v", len(recs), err)
	}

	// Deleting a retired store works, and a store created again is
	// journaled.
	c.okStatus("DELETE", s.storePath("kv", "sessions", "", 0), nil, nil)
	h1.ok("POST", s.journal(s.epoch, ""), map[string]any{"after": 0, "entries": []any{entry("a", "new")}}, &r)
	if r.Head != 1 || r.Incarnation == inc {
		t.Fatalf("recreated store: %+v", r)
	}
}

// Only KV and D1 move to replicated DO storage: the R2 index stays
// journaled for the blob sweep (ADR-060 T.26). D1 retires like KV.
func TestStoreRetireKinds(t *testing.T) {
	t.Parallel()
	s := newStoreEnv(t)
	h1 := s.e.asHost("h1")
	for _, kind := range []string{"r2", "d1"} {
		var r StoreAppendResult
		h1.ok("POST", s.storePath(kind, "things", "journal", s.epoch), map[string]any{"after": 0, "entries": []any{entry("", "x")}}, &r)
		body := map[string]any{"after": r.Head, "incarnation": r.Incarnation}
		if kind == "r2" {
			h1.fail("POST", s.storePath(kind, "things", "retire", s.epoch), body, 409, "store_not_replicable")
			continue
		}
		h1.ok("POST", s.storePath(kind, "things", "retire", s.epoch), body, nil)
	}
}

// A workload with replicas shares its stores through mgmt's journal
// (ADR-060 I.16): its stores can't retire.
func TestStoreRetireReplicaGroup(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	c := e.c
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	for _, h := range []string{"h1", "h2"} {
		e.asHost(h).ok("PUT", "/v1/hosts/"+h, map[string]any{"capacityNodes": 100, "tiers": []string{"process"}}, nil)
	}
	bundle := makeBundle(t, map[string]string{"tailworks.jsonc": `{ "replicas": 2, "tailnet": { "tags": ["tag:tw-web"] } }`, "dist/index.js": "export default {}"})
	var dep DeployResponse
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn.TenantID, "workload": "web", "bundle": bundle}, &dep)
	keepLease(t, e.m, dep.Host, tn.TenantID, "web", dep.Epoch)
	e.asHost(dep.Host).fail("POST", fmt.Sprintf("/v1/tenants/%s/workloads/web/stores/kv/cache/retire?epoch=%d", tn.TenantID, dep.Epoch),
		map[string]any{"after": 0, "incarnation": "si_x"}, 409, "store_not_replicable")
}

// The first retire raises the database's minimum tw-mgmt version, so an
// older tw-mgmt refuses to open it rather than serve a retired journal
// (ADR-060 REC.17); it never lowers it, and dev builds leave it. SQLite
// always; Postgres with TW_TEST_POSTGRES_DSN (make test-pg).
func TestStoreRetireRaisesMinBinary(t *testing.T) {
	t.Parallel()
	forEachStore(t, func(t *testing.T, s *SQLStore) {
		ctx := context.Background()
		minBinary := func() string {
			t.Helper()
			_, meta, err := readSchema(ctx, s.db)
			if err != nil {
				t.Fatal(err)
			}
			return meta[metaMinBinary]
		}
		before := minBinary()
		for i, name := range []string{"a", "b", "c", "d"} {
			if _, err := s.CreateStore(ctx, StoreInfo{TenantID: "tn", Workload: "w", Kind: "kv", Name: name, Incarnation: "si_" + name, CreatedAt: 1, UpdatedAt: 1}); err != nil {
				t.Fatal(err)
			}
			v := []string{"dev", "99.1.0", "98.0.0", "99.2.0"}[i]
			st, retired, err := s.RetireStore(ctx, "tn", "w", "kv", name, "si_"+name, 0, "h1", 10, v)
			if err != nil || !retired || st.Retired == nil {
				t.Fatalf("retire %s: %+v %v %v", name, st, retired, err)
			}
			want := map[string]string{"a": before, "b": "99.1.0", "c": "99.1.0", "d": "99.2.0"}[name]
			if got := minBinary(); got != want {
				t.Fatalf("after retiring %s with %s: min_binary_version %q, want %q", name, v, got, want)
			}
		}
		// A retired store takes no appends.
		_, err := s.AppendStore(ctx, "tn", "w", "kv", "b", "si_b", 0, []storeEntryIn{{Data: []byte("x")}},
			func(_ int64, d []byte) ([]byte, error) { return d, nil }, 1<<20, 0, 11)
		if err != errStoreRetired {
			t.Fatalf("append to a retired store: %v, want errStoreRetired", err)
		}
	})
}
