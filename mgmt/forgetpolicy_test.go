package mgmt

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/policy"
	"github.com/tailscale/hujson"
)

// forgetPolicyJSON is policy p as canonical JSON.
func forgetPolicyJSON(t *testing.T, p string) string {
	t.Helper()
	std, err := hujson.Standardize([]byte(p))
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(std, &v); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func forgetPolicyApp(t *testing.T, name, tag, connects string) []byte {
	return makeBundle(t, map[string]string{
		"tailworks.jsonc": `{"name": "` + name + `", "tailnet": {"tags": ["` + tag + `"], "connects": ` + connects + `}}`,
		"dist/index.js":   "export default {}",
	})
}

// forgetPolicyEnv: a tenant with Policy File write, a host, and apps a
// (tag:tw-wl-a → tag:db) and b (tag:tw-wl-b → tag:tw-wl-a:8080), each
// with its policy applied, deployed and undeployed.
func forgetPolicyEnv(t *testing.T) (*testEnv, string) {
	e := newTestEnv(t)
	e.ts.policy = operatorOnly
	grantPolicyWrite(e)
	tn := v1Tenant(t, e, "t.ts.net", nil)
	v1Host(t, e, "h1")
	for _, app := range []struct{ name, tag, connects string }{
		{"a", "tag:tw-wl-a", `["tag:db"]`},
		{"b", "tag:tw-wl-b", `["tag:tw-wl-a:8080"]`},
	} {
		b := forgetPolicyApp(t, app.name, app.tag, app.connects)
		var pr PolicyApplyResult
		e.c.ok("POST", "/v1/tenants/"+tn+"/workloads/"+app.name+"/policy", map[string]any{"bundle": b}, &pr)
		if !pr.Changed || !pr.Preflight.OK {
			t.Fatalf("apply %s: %+v", app.name, pr)
		}
		var dep DeployResponse
		e.c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": app.name, "bundle": b}, &dep)
		e.c.ok("DELETE", "/v1/deployments/"+dep.DeploymentID, nil, nil)
	}
	return e, tn
}

// TestForgetRemovesPolicy (issue #850): forgetting a removes what was
// written for it and nobody else needs (its grant to tag:db, its caller
// grant), keeps tag:tw-wl-a (b connects to it), and nothing of the
// operator's; forgetting b then removes the rest, back to the operator's
// policy.
func TestForgetRemovesPolicy(t *testing.T) {
	t.Parallel()
	e, tn := forgetPolicyEnv(t)
	before, _ := e.policyState()

	var res WorkloadForgotten
	e.c.ok("DELETE", "/v1/tenants/"+tn+"/workloads/a", nil, &res)
	wantA := policy.Snippet{Grants: []map[string]any{
		{"src": []string{"tag:tw-wl-a"}, "dst": []string{"tag:db"}, "ip": []string{"tcp:80"}},
		{"src": []string{"autogroup:member"}, "dst": []string{"tag:tw-wl-a"}, "ip": []string{"tcp:80"}},
	}}
	after, _ := e.policyState()
	if res.PolicyNotRemoved != "" || res.PolicyRemoved != wantA.HuJSON() {
		t.Fatalf("forget a: removed\n%s\nnot removed %q", res.PolicyRemoved, res.PolicyNotRemoved)
	}
	if err := policy.VerifyRemovalOnly([]byte(before), []byte(after), wantA); err != nil {
		t.Fatal(err)
	}
	for _, stays := range []string{"// our tailnet", "// the database", "// keep me", `"tag:tw-wl-a"`, `"tag:tw-wl-b"`} {
		if !strings.Contains(after, stays) {
			t.Fatalf("forget a removed %s:\n%s", stays, after)
		}
	}

	e.c.ok("DELETE", "/v1/tenants/"+tn+"/workloads/b", nil, &res)
	final, _ := e.policyState()
	if res.PolicyNotRemoved != "" || !strings.Contains(res.PolicyRemoved, `"tag:tw-wl-a"`) || !strings.Contains(res.PolicyRemoved, `"tag:tw-wl-b"`) {
		t.Fatalf("forget b: removed\n%s\nnot removed %q", res.PolicyRemoved, res.PolicyNotRemoved)
	}
	if forgetPolicyJSON(t, final) != forgetPolicyJSON(t, operatorOnly) {
		t.Fatalf("after both forgets the policy isn't the operator's again:\n%s", final)
	}
	recs := auditKinds(t, e, tn, "policy_remove")
	if len(recs) != 2 || recs[0].Code != "" || !strings.Contains(string(recs[0].Detail), `"newETag"`) || !strings.Contains(string(recs[1].Detail), "tag:tw-wl-b") {
		t.Fatalf("policy_remove audit records: %+v", recs)
	}
}

// TestForgetPolicyKeptOrReported: keepPolicy leaves the policy alone; a
// caller that may not write the policy, or a credential without Policy
// File write, gets the entries listed and the forget still succeeds.
func TestForgetPolicyKeptOrReported(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, tn := forgetPolicyEnv(t)
	before, writes := e.policyState()

	var res WorkloadForgotten
	e.c.ok("DELETE", "/v1/tenants/"+tn+"/workloads/a?keepPolicy=true", nil, &res)
	if res.PolicyRemoved != "" || res.PolicyNotRemoved != "" {
		t.Fatalf("keepPolicy: %+v", res)
	}
	if p, n := e.policyState(); p != before || n != writes {
		t.Fatalf("keepPolicy wrote the policy")
	}

	// b, by a non-admin: listed, not written.
	res, err := e.m.ForgetWorkload(ctx, tn, "b", "", "dev@example.com", forgetPolicyOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if res.PolicyRemoved != "" || !strings.Contains(res.PolicyNotRemoved, "only a tailworks admin") || !strings.Contains(res.PolicyNotRemoved, `"tag:tw-wl-b"`) {
		t.Fatalf("non-admin: %+v", res)
	}
	if p, _ := e.policyState(); p != before {
		t.Fatalf("a non-admin's forget wrote the policy")
	}
}

// TestForgetPolicyWriteDenied: without Policy File write the forget goes
// through and says what to remove.
func TestForgetPolicyWriteDenied(t *testing.T) {
	t.Parallel()
	e, tn := forgetPolicyEnv(t)
	before, _ := e.policyState()
	e.ts.mu.Lock()
	c := e.ts.oauthClients[envOAuthClient]
	c.scopes = nil
	for _, s := range e.ts.oauthClients[envOAuthClient].scopes {
		if s != "policy_file" {
			c.scopes = append(c.scopes, s)
		}
	}
	e.ts.oauthClients[envOAuthClient] = c
	e.ts.mu.Unlock()
	var res WorkloadForgotten
	e.c.ok("DELETE", "/v1/tenants/"+tn+"/workloads/a", nil, &res)
	if res.Deployments != 1 || res.PolicyRemoved != "" || !strings.Contains(res.PolicyNotRemoved, "Policy File write") || !strings.Contains(res.PolicyNotRemoved, `"tag:db"`) {
		t.Fatalf("%+v", res)
	}
	if p, _ := e.policyState(); p != before {
		t.Fatal("policy changed")
	}
	if recs := auditKinds(t, e, tn, "policy_remove"); len(recs) != 1 || recs[0].Code != "policy_write_denied" {
		t.Fatalf("audit: %+v", recs)
	}
}

// TestForgetPolicyOperatorEntriesStay: entries the operator wrote, even
// ones equal to what a would need, are in no policy_apply record: nothing
// is removed.
func TestForgetPolicyOperatorEntriesStay(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	e.ts.policy = `{
  "tagOwners": {"tag:tw": ["autogroup:admin"], "tag:tw-wl-a": ["autogroup:admin", "tag:tw"], "tag:db": ["autogroup:admin"]},
  "grants": [{"src": ["tag:tw-wl-a"], "dst": ["tag:db"], "ip": ["tcp:80"]}, {"src": ["autogroup:member"], "dst": ["tag:tw-wl-a"], "ip": ["tcp:80"]}],
}`
	grantPolicyWrite(e)
	tn := v1Tenant(t, e, "t.ts.net", nil)
	v1Host(t, e, "h1")
	var dep DeployResponse
	e.c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": "a", "bundle": forgetPolicyApp(t, "a", "tag:tw-wl-a", `["tag:db"]`)}, &dep)
	e.c.ok("DELETE", "/v1/deployments/"+dep.DeploymentID, nil, nil)
	before, writes := e.policyState()
	var res WorkloadForgotten
	e.c.ok("DELETE", "/v1/tenants/"+tn+"/workloads/a", nil, &res)
	if res.PolicyRemoved != "" || res.PolicyNotRemoved != "" {
		t.Fatalf("%+v", res)
	}
	if p, n := e.policyState(); p != before || n != writes {
		t.Fatal("the operator's entries were touched")
	}
}

// TestForgetPolicyRemoval: what others need, owner tags and reserved
// tags stay; a grant stays when any of its src → dst pairs is needed.
func TestForgetPolicyRemoval(t *testing.T) {
	t.Parallel()
	others := newForgetPolicyNeeds()
	others.tags["tag:tw-shared"] = true
	others.tags[PublicTag] = true
	others.tags["tag:tw-team"] = true // an owner tag
	others.pairs[[2]string{"tag:tw-b", "tag:db"}] = true
	others.services["svc:b"] = true
	written := policy.Snippet{
		TagOwners: map[string][]string{"tag:tw-a": {"autogroup:admin"}, "tag:tw-shared": {"autogroup:admin"}, "tag:tw-team": {"autogroup:admin"}, "tag:tw-host": {"tag:tw"}},
		Grants: []map[string]any{
			{"src": []string{"tag:tw-a"}, "dst": []string{"tag:db"}, "ip": []string{"tcp:80"}},
			{"src": []string{"tag:tw-a", "tag:tw-b"}, "dst": []string{"tag:db"}, "ip": []string{"tcp:5432"}},
		},
		NodeAttrs:     policy.PublicSnippet().NodeAttrs,
		AutoApprovers: policy.AutoApprovers{Services: map[string][]string{"svc:a": {"tag:tw-a"}, "svc:b": {"tag:tw-b"}}},
	}
	r := forgetPolicyRemoval(written, others)
	want := policy.Snippet{
		TagOwners:     map[string][]string{"tag:tw-a": {"autogroup:admin"}},
		Grants:        written.Grants[:1],
		AutoApprovers: policy.AutoApprovers{Services: map[string][]string{"svc:a": {"tag:tw-a"}}},
	}
	if r.HuJSON() != want.HuJSON() {
		t.Fatalf("removal\n%s\nwant\n%s", r.HuJSON(), want.HuJSON())
	}
}
