package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/auditfmt"
)

// TestAuditPageHidesPlumbing (#406): the audit page hides the kinds
// `tw audit` hides, says how many, and shows them with ?all=1 or an
// event filter.
func TestAuditPageHidesPlumbing(t *testing.T) {
	f := populatedAPI()
	au := f.routes["GET /v1/audit"].(map[string]any)
	for i, k := range []string{"secret_release", "credential", "secret_release"} {
		au["items"] = append(au["items"].([]any), map[string]any{"seq": 20 + i, "chain": "mgmt", "ts": "2026-11-21T00:00:00Z", "tenantID": "tn_1",
			"kind": k, "source": "mgmt", "detail": map[string]any{"names": []any{"PLUMBINGMARK"}}, "prevHash": "", "hash": "h"})
	}
	h := serve(t, f)
	body := get(t, h, "/ui/audit?tenant=tn_1").Body.String()
	if !strings.Contains(body, "3 plumbing records hidden (credential ×1, secret_release ×2) on this page") || strings.Contains(body, "PLUMBINGMARK") {
		t.Errorf("default audit page does not hide plumbing:\n%s", body)
	}
	if !strings.Contains(body, `href="/ui/audit?all=1&amp;limit=100&amp;tenant=tn_1"`) {
		t.Errorf("no show-all link keeping the filters:\n%s", body)
	}
	for _, p := range []string{"/ui/audit?all=1", "/ui/audit?kind=secret_release"} {
		b := get(t, h, p).Body.String()
		if strings.Contains(b, "plumbing records hidden") || !strings.Contains(b, "PLUMBINGMARK") {
			t.Errorf("%s hides plumbing", p)
		}
	}
	// Every hidden kind is a real AuditKind.
	_, kinds := uiSpecEnums()
	for _, k := range auditfmt.PlumbingKinds() {
		if !slices.Contains(kinds, k) {
			t.Errorf("plumbing kind %q is not an AuditKind", k)
		}
	}
}
