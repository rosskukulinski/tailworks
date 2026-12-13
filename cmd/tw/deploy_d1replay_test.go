package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/mgmt"
)

// d1ReplayApp is an app with two D1 databases: notes-db's migrations use
// non-deterministic SQL, audit-db's don't.
func d1ReplayApp(t *testing.T) *app {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, s string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("migrations/0001_notes.sql", "CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT, created_at TEXT DEFAULT CURRENT_TIMESTAMP);")
	write("migrations/0002_keys.sql", "ALTER TABLE notes ADD COLUMN key INTEGER DEFAULT (random());")
	write("audit/0001_audit.sql", "CREATE TABLE audit (id INTEGER PRIMARY KEY, what TEXT);")
	a := &app{Dir: dir, Name: "notes", Cfg: &mgmt.TwConfig{}, Wrangler: map[string]any{
		"d1_databases": []any{
			map[string]any{"binding": "DB", "database_name": "notes-db"},
			map[string]any{"binding": "AUDIT", "database_name": "audit-db", "migrations_dir": "audit"},
		},
	}}
	return a
}

// fakeHostAPI serves GET /v1/hosts/{id} with the given features.
func fakeHostAPI(t *testing.T, features []string) *mgmtapi.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || !strings.HasPrefix(r.URL.Path, "/v1/hosts/") {
			http.Error(w, `{"error":{"code":"not_found"}}`, 404)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"hostID": strings.TrimPrefix(r.URL.Path, "/v1/hosts/"), "features": features})
	}))
	t.Cleanup(srv.Close)
	mc, err := mgmtapi.NewClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return mc
}

// tw deploy warns, once per database, when a D1 migration uses
// non-deterministic SQL and the workload's host has no DO bucket; it says
// nothing when the host has one, or for a database whose migrations are
// deterministic (#915, ADR-038 as amended).
func TestD1ReplayWarning(t *testing.T) {
	t.Parallel()
	a := d1ReplayApp(t)
	uses, err := d1ReplayUses(a)
	if err != nil {
		t.Fatal(err)
	}
	if len(uses) != 1 || len(uses["notes-db"]) != 2 ||
		uses["notes-db"][0] != "0001_notes.sql: CURRENT_TIMESTAMP" || uses["notes-db"][1] != "0002_keys.sql: random()" {
		t.Fatalf("uses: %q", uses)
	}

	var res deployResult
	noteD1Replay(context.Background(), fakeHostAPI(t, []string{"kv", "d1"}), a, "h-mini", true, &res)
	if len(res.Warnings) != 1 {
		t.Fatalf("no bucket: warnings %q", res.Warnings)
	}
	w := res.Warnings[0]
	for _, want := range []string{"D1 database notes-db is journaled in mgmt (host h-mini has no DO bucket)", "0001_notes.sql: CURRENT_TIMESTAMP; 0002_keys.sql: random()", "docs/d1.md"} {
		if !strings.Contains(w, want) {
			t.Errorf("warning lacks %q:\n%s", want, w)
		}
	}
	if strings.Contains(w, "audit-db") {
		t.Errorf("audit-db's migrations are deterministic:\n%s", w)
	}

	res = deployResult{}
	noteD1Replay(context.Background(), fakeHostAPI(t, []string{"kv", "d1", "do-bucket:abc123"}), a, "h-mini", true, &res)
	if len(res.Warnings) != 0 {
		t.Fatalf("with a bucket: warnings %q", res.Warnings)
	}

	// A lookup that fails says nothing: the deploy is done either way.
	res = deployResult{}
	mc, _ := mgmtapi.NewClient("http://127.0.0.1:1")
	noteD1Replay(context.Background(), mc, a, "h-mini", true, &res)
	if len(res.Warnings) != 0 {
		t.Fatalf("lookup failed: warnings %q", res.Warnings)
	}

	// No D1 at all: nothing to scan, no call.
	res = deployResult{}
	noteD1Replay(context.Background(), mc, &app{Dir: t.TempDir(), Name: "plain", Cfg: &mgmt.TwConfig{}, Wrangler: map[string]any{}}, "h-mini", true, &res)
	if len(res.Warnings) != 0 {
		t.Fatalf("no D1: warnings %q", res.Warnings)
	}
}
