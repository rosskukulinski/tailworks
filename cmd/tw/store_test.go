package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// TestCLIStoreRecover (ADR-060): tw store recover checks its arguments,
// resolves a binding to the store's name, asks first, and refuses a store
// that never handed over (its journal is live).
func TestCLIStoreRecover(t *testing.T) {
	e := newPubEnv(t)
	app := t.TempDir()
	os.WriteFile(filepath.Join(app, "tailworks.jsonc"), []byte(`{ "name": "support", "tailnet": { "tags": ["tag:tw-wl-support"] } }`), 0o644)
	os.WriteFile(filepath.Join(app, "wrangler.jsonc"), []byte(`{"name": "support", "main": "src/index.js", "compatibility_date": "2026-04-01",
  "d1_databases": [{ "binding": "DB", "database_name": "app-db", "database_id": "6c1a…" }]}`), 0o644)
	t.Chdir(app)
	if _, err := e.m.AppendStore(context.Background(), e.tenantID, "support", "d1", "app-db", "", nil, 0, "", []mgmt.StoreEntryIn{{Data: []byte(`{"v":1}`)}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"recover", "d1", "DB"}, "--from-journal"},
		{[]string{"recover", "r2", "files", "--from-journal", "--yes"}, "d1 and kv"},
		{[]string{"recover", "d1"}, "kind and name"},
		{[]string{"recover", "d1", "DB", "--from-journal", "--json"}, "confirmation_required"},
		// DB resolves to app-db, which is journaled: nothing to recover.
		{[]string{"recover", "d1", "DB", "--from-journal", "--yes"}, "never handed over"},
	} {
		out, err := e.call(t, cmdStore, tc.args...)
		if err == nil || !strings.Contains(err.Error()+out, tc.want) {
			t.Errorf("tw store %v: %v\n%s\nwant an error mentioning %q", tc.args, err, out, tc.want)
		}
	}
}
