package mgmt

import (
	"bytes"
	"strings"
	"testing"
)

// TestAPIHeartbeatAssignmentsVersion (#898): the heartbeat reply carries
// the host's assignments version, stable across heartbeats and changed
// by a deploy; the batched renewals revoke exactly the lost entries; the
// batched statuses reach the deployment view; the listing still pages by
// createdAt.
func TestAPIHeartbeatAssignmentsVersion(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	c, h1 := e.c, e.asHost("h1")
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 100, "tiers": []string{"process"}}, nil)
	hb := func(body map[string]any) HeartbeatResponse {
		var r HeartbeatResponse
		if body["leases"] == nil {
			body["leases"] = []any{}
		}
		body["liveNodes"] = 0
		h1.ok("PUT", "/v1/hosts/h1/status", body, &r)
		return r
	}
	v0 := hb(map[string]any{}).AssignmentsVersion
	if v0 == "" {
		t.Fatal("no assignmentsVersion in the heartbeat reply")
	}
	if v := hb(map[string]any{}).AssignmentsVersion; v != v0 {
		t.Fatalf("version moved without a change: %s then %s", v0, v)
	}
	bundle := makeBundle(t, map[string]string{"tailworks.jsonc": testTwJSONC, "dist/index.js": "export default {}"})
	var dep DeployResponse
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn.TenantID, "workload": "support", "bundle": bundle}, &dep)
	lease := LeaseName(tn.TenantID, "support")
	r := hb(map[string]any{"leases": []map[string]any{{"namespace": lease, "epoch": dep.Epoch}, {"namespace": "other/ns", "epoch": 1}},
		"deployments": []map[string]any{{"deploymentID": dep.DeploymentID, "status": "active"}}})
	v1 := r.AssignmentsVersion
	if v1 == "" || v1 == v0 {
		t.Fatalf("version after the deploy: %q (before %q)", v1, v0)
	}
	if len(r.Revoke) != 1 || r.Revoke[0] != "other/ns" {
		t.Fatalf("revoke %v, want the lease this host doesn't hold only", r.Revoke)
	}
	if v := hb(map[string]any{"leases": []map[string]any{{"namespace": lease, "epoch": dep.Epoch}}}).AssignmentsVersion; v != v1 {
		t.Fatalf("version moved on a heartbeat: %s then %s", v1, v)
	}
	var dv DeploymentView
	c.ok("GET", "/v1/deployments/"+dep.DeploymentID, nil, &dv)
	if dv.Status != "active" {
		t.Fatalf("deployment status %q after the heartbeat reported active", dv.Status)
	}
	var as []struct {
		Assignment
		CreatedAt int64 `json:"createdAt"`
	}
	h1.items("/v1/hosts/h1/assignments", &as)
	if len(as) != 1 || as[0].DeploymentID != dep.DeploymentID || as[0].CreatedAt == 0 || as[0].Epoch != dep.Epoch {
		t.Fatalf("assignments %+v", as)
	}
	var metrics bytes.Buffer
	Metrics().WritePrometheus(&metrics)
	for _, line := range []string{"tw_platform_assignments_lists_total ", "tw_platform_assignments_list_duration_seconds_count "} {
		if !strings.Contains(metrics.String(), "\n"+line) {
			t.Fatalf("no %q on /metrics after a listing", line)
		}
	}
	// A redeploy is a change.
	var dep2 DeployResponse
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn.TenantID, "workload": "support", "bundle": bundle}, &dep2)
	if v := hb(map[string]any{"leases": []map[string]any{{"namespace": lease, "epoch": dep2.Epoch}}}).AssignmentsVersion; v == v1 || v == v0 {
		t.Fatalf("version after the redeploy: %q (was %q)", v, v1)
	}
}
