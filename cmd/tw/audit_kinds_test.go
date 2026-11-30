package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// tw audit's text view hides plumbing kinds and says how many; --all,
// --kind and --json show every record, and -n counts what is shown (#406).
func TestAuditHidesPlumbing(t *testing.T) {
	kinds := []string{"deploy", "secret_release", "credential", "secret_release", "kill", "credential", "deploy"} // oldest first
	var recs []mgmt.AuditRecord
	for i, k := range kinds {
		recs = append(recs, mgmt.AuditRecord{Seq: int64(i + 1), Chain: "mgmt", TS: fmt.Sprintf("2026-11-24T10:00:%02d.000Z", i+1), TenantID: "tn_1", Kind: k, ActingFor: "a@x"})
	}
	var mu sync.Mutex
	var lastQuery string
	dir := fakeLinkedMgmt(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/objects":
			writeJSON(w, map[string]any{"items": []mgmt.Object{}, "nextCursor": nil})
		case "/v1/audit":
			q := r.URL.Query()
			mu.Lock()
			lastQuery = r.URL.RawQuery
			mu.Unlock()
			var all []mgmt.AuditRecord
			for _, rec := range recs {
				if len(q["kind"]) == 0 || slices.Contains(q["kind"], rec.Kind) {
					all = append(all, rec)
				}
			}
			if q.Get("order") == "desc" {
				slices.Reverse(all)
			}
			limit, _ := strconv.Atoi(q.Get("limit"))
			off, _ := strconv.Atoi(q.Get("cursor"))
			end := min(off+limit, len(all))
			var next *string
			if end < len(all) {
				s := strconv.Itoa(end)
				next = &s
			}
			writeJSON(w, map[string]any{"items": all[off:end], "nextCursor": next, "chains": []mgmt.ChainStatus{{Chain: "mgmt", OK: true}}, "verified": true})
		default:
			w.WriteHeader(404)
			writeJSON(w, map[string]any{"code": "not_found", "message": r.URL.Path})
		}
	})
	run := func(args ...string) string {
		t.Helper()
		out, err := captureStdout(t, func() error { return cmdAudit(append([]string{"--state-dir", dir}, args...)) })
		jsonOut = false
		if err != nil {
			t.Fatalf("tw audit %v: %v\n%s", args, err, out)
		}
		return out
	}
	lines := func(out string) (ks []string) {
		for _, l := range strings.Split(out, "\n") {
			if f := strings.Fields(l); len(f) > 1 && strings.HasPrefix(f[0], "2026-") {
				ks = append(ks, f[1])
			}
		}
		return ks
	}

	out := run()
	if got := lines(out); !slices.Equal(got, []string{"deploy", "kill", "deploy"}) ||
		!strings.Contains(out, "3 records · chain verified\n") ||
		!strings.Contains(out, "4 plumbing records hidden (credential ×2, secret_release ×2); --all or --kind <kind> shows them\n") {
		t.Fatalf("tw audit:\n%s", out)
	}
	// -n counts the records shown, not the hidden ones in between.
	out = run("-n", "2")
	if got := lines(out); !slices.Equal(got, []string{"kill", "deploy"}) || !strings.Contains(out, "older records") {
		t.Fatalf("tw audit -n 2:\n%s", out)
	}
	out = run("--all")
	if got := lines(out); len(got) != len(kinds) || strings.Contains(out, "hidden") {
		t.Fatalf("tw audit --all:\n%s", out)
	}
	out = run("--kind", "credential,kill")
	if got := lines(out); !slices.Equal(got, []string{"credential", "kill", "credential"}) || strings.Contains(out, "hidden") {
		t.Fatalf("tw audit --kind credential,kill:\n%s", out)
	}
	mu.Lock()
	if !strings.Contains(lastQuery, "kind=credential&kind=kill") {
		t.Errorf("--kind query: %s", lastQuery)
	}
	mu.Unlock()
	// --json is complete: scripts see every record.
	var res auditResult
	if err := json.Unmarshal([]byte(run("--json")), &res); err != nil || len(res.Lines) != len(kinds) {
		t.Fatalf("tw audit --json: %v %+v", err, res)
	}
}
