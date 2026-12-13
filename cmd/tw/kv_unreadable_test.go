package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/schema"
)

// TestCLIKVListUnreadable (issue #998): `tw kv key ls` says, after the
// keys, how many journal entries the namespace's listing left out as
// unreadable (and `unreadable` with --json); a listing with none says
// nothing. Against a stub mgmt, since nothing that writes through KV can
// make such an entry (mgmt.TestKVListCountsUnreadable writes them to the
// store directly).
func TestCLIKVListUnreadable(t *testing.T) {
	unreadable := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		switch {
		case r.URL.Path == "/v1/whoami":
			fmt.Fprint(w, `{"kind":"admin","admin":true,"actor":"dev@example.com","tenants":[],"approveGrants":[],"mgmt":{"tailnet":"x.ts.net"}}`)
		case r.URL.Path == "/v1/tenants":
			fmt.Fprint(w, `{"items":[{"tenantID":"tn_x","tailnet":"x.ts.net","mintMode":"oauth"}]}`)
		case strings.HasSuffix(r.URL.Path, "/stores/kv/oauth/keys"):
			page := map[string]any{"keys": []map[string]any{{"name": "client:1"}, {"name": "grant:1", "expiration": 4102444800}}, "listComplete": true}
			if unreadable > 0 {
				page["unreadable"] = unreadable
			}
			json.NewEncoder(w).Encode(page)
		default:
			w.WriteHeader(404)
			fmt.Fprint(w, `{"code":"not_found","message":"stub has no `+r.URL.Path+`"}`)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "link.json"), []byte(`{"endpoint":"`+srv.URL+`","linkedAt":"2026-11-14T00:00:00Z"}`), 0o600)
	t.Chdir(t.TempDir()) // no app here: --workload and --namespace name the namespace
	ls := func(extra ...string) string {
		t.Helper()
		args := append([]string{"--state-dir", dir, "key", "ls", "--workload", "support", "--namespace", "oauth"}, extra...)
		out, err := captureStdout(t, func() error { return cmdKV(args) })
		if err != nil {
			t.Fatalf("tw kv %v: %v\n%s", args, err, out)
		}
		return out
	}

	if out := ls(); !strings.Contains(out, `"client:1"`) || strings.Contains(out, "unreadable") {
		t.Fatalf("no unreadable entries:\n%s", out)
	}
	unreadable = 2
	if out := ls(); !strings.Contains(out, `"grant:1"`) || !strings.Contains(out, "\n  2 unreadable entries left out (") {
		t.Fatalf("2 unreadable entries:\n%s", out)
	}
	unreadable = 1
	if out := ls(); !strings.Contains(out, "\n  1 unreadable entry left out (") {
		t.Fatalf("1 unreadable entry:\n%s", out)
	}
	var v map[string]any
	out := ls("--json")
	if err := json.Unmarshal([]byte(out), &v); err != nil || v["unreadable"] != float64(1) || len(v["keys"].([]any)) != 2 {
		t.Fatalf("--json: %v\n%s", err, out)
	}
	if ps, err := schema.CheckCLI("kv key list", v); err != nil || len(ps) > 0 {
		t.Fatalf("--json vs the CLI schema: %v %v", ps, err)
	}
	unreadable = 0
	var none map[string]any
	if err := json.Unmarshal([]byte(ls("--json")), &none); err != nil {
		t.Fatal(err)
	} else if _, ok := none["unreadable"]; ok {
		t.Fatalf("--json with no unreadable entries has the field: %v", none)
	}
}
