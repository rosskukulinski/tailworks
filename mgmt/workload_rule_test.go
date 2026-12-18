package mgmt

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDeployWorkloadNameRule: mgmt refuses a workload name hostd/gen would
// refuse (bundle.ValidWorkload, #1129), at both layers: the spec's pattern
// (through the validating client) and the deploy's own check (noSpec, a
// handler with the validator off).
func TestDeployWorkloadNameRule(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	c := e.c
	e.expectSpecErr(func(err error) bool { return strings.Contains(err.Error(), "{0,40}") }) // these violations are the point
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	bundle := noConfigBundle(t)
	ns := []ClassConfig{{Class: "A", Tags: []string{"tag:ttest"}}}
	body := func(w string) map[string]any {
		return map[string]any{"tenantID": tn.TenantID, "workload": w, "bundle": bundle, "namespaces": ns}
	}
	bad := []string{
		strings.Repeat("a", 42), // hostd's limit is 41
		strings.Repeat("a", 63), // the old spec limit
		"MyWorker",
		"-lead",
		"a_b",
	}
	for _, w := range bad {
		c.fail("POST", "/v1/deployments", body(w), 400, "bad_request")
		c.fail("POST", "/v1/deployments?dryRun=true", body(w), 400, "bad_request")
		for _, path := range []string{"/v1/deployments", "/v1/deployments?dryRun=true"} {
			st, eb := noSpec(t, e, "POST", path, body(w))
			if st != 400 || eb["code"] != "bad_request" {
				t.Fatalf("no-spec POST %s workload %q: got %d %v, want 400 bad_request", path, w, st, eb)
			}
			if msg, _ := eb["message"].(string); !strings.Contains(msg, "at most 41 characters") {
				t.Fatalf("no-spec POST %s workload %q: message %q does not state the rule", path, w, msg)
			}
		}
	}
	// The path parameter has the same rule.
	c.fail("GET", "/v1/tenants/"+tn.TenantID+"/workloads/"+strings.Repeat("a", 42)+"/secrets", nil, 400, "bad_request")
}

// noSpec calls the local (admin) handler with the spec validator off
// (Server.specValidationOff), so the handler's own checks answer. direct
// can't: the validator now runs inside Server.Handler (validate_requests.go).
func noSpec(t *testing.T, e *testEnv, method, path string, body any) (int, map[string]any) {
	t.Helper()
	h := LocalHandler((&Server{M: e.m, specValidationOff: true}).Handler(), e.token)
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "http://tw-mgmt"+path, bytes.NewReader(b))
	r.Header.Set(HostTokenHeader, e.token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}
