package mgmt

import (
	"strings"
	"testing"
)

// TestDeployWorkloadNameRule: mgmt refuses a workload name hostd/gen would
// refuse (bundle.ValidWorkload, #1129), at both layers: the spec's pattern
// (through the validating client) and the deploy's own check (direct, a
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
			st, eb := direct(t, e, "", "POST", path, body(w))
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

// TestWorkloadNameRuleOutsideDeploy: every handler that takes a workload
// name checks it with the deploy's rule (workloadNameErr, #1138), not the
// older 63-character label, so with the spec validator off a 42-character
// name or one with a leading - is refused by the handler itself.
func TestWorkloadNameRuleOutsideDeploy(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	var tn struct{ TenantID string }
	e.c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	wl := "/v1/tenants/" + tn.TenantID + "/workloads/"
	type call struct {
		name, method, path string // path: %s is the workload
		body               any
	}
	calls := []call{
		{"d1", "POST", wl + "%s/d1/db/query", map[string]any{"queries": []any{map[string]any{"sql": "SELECT 1"}}}},
		{"logs", "GET", wl + "%s/logs", nil},
		{"previews", "GET", wl + "%s/previews", nil},
		{"promote", "POST", wl + "%s/promotions", map[string]any{"preview": "abc"}},
		{"public", "PATCH", wl + "%s/public", map[string]any{"exposed": true}},
		{"queues", "POST", "/v1/tenants/" + tn.TenantID + "/queues/jobs/messages/pull?workload=%s&epoch=1", map[string]any{}},
		{"rollback", "POST", wl + "%s/rollbacks", map[string]any{}},
		{"secrets", "GET", wl + "%s/secrets", nil},
		{"servicebind", "GET", wl + "%s/service-bindings/API?epoch=1", nil},
		{"stores", "GET", wl + "%s/stores/kv/cache", nil},
	}
	for _, w := range []string{strings.Repeat("a", 42), "-lead"} {
		for _, c := range calls {
			path := strings.Replace(c.path, "%s", w, 1)
			st, eb := direct(t, e, "", c.method, path, c.body)
			msg, _ := eb["message"].(string)
			if st != 400 || eb["code"] != "bad_request" || !strings.Contains(msg, "at most 41 characters") {
				t.Errorf("%s: %s %s: got %d %v, want 400 bad_request stating the workload rule", c.name, c.method, path, st, eb)
			}
		}
	}
}
