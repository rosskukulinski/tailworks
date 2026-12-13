package mgmt

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// A request that names its namespaces needs no tailworks.jsonc, so a deploy
// and its dry run allow a bundle without one. A tailworks.jsonc that is in
// the bundle but can't be read is refused by both, namespaces or not
// (#1089). The dry run used to answer 200 for it when namespaces were
// named, while the deploy refused it, or went on without the whole file
// when only a field mgmt reads was mistyped.

// unreadableTw are tailworks.jsonc files that are in the bundle but that
// BundleConfig can't read: hostd refuses the first two too, and the last
// has a field only mgmt reads, mistyped. Configs past hostd's bounds are
// TestAPIDeployRefusesUnboundedJSONC's.
var unreadableTw = []struct{ name, tw string }{
	{"empty", ""},
	{"syntax error", `{"tailnet": {"tags": ["tag:ttest"]`},
	{"mistyped field", `{"replicas": "two", "tailnet": {"tags": ["tag:ttest"]}}`},
}

// TestBundleConfigNoFile (#1089): BundleConfig's error is errNoTwConfig
// only for a bundle with no tailworks.jsonc at its root, where hostd finds
// no config either (one under app/ doesn't count). A tailworks.jsonc that
// is there but can't be read, or a tar hostd refuses, is another error.
func TestBundleConfigNoFile(t *testing.T) {
	t.Parallel()
	for name, b := range map[string][]byte{
		"no tailworks.jsonc":       makeBundle(t, map[string]string{"index.js": "export default {}"}),
		"app/tailworks.jsonc only": tarOf(t, reg("app/tailworks.jsonc", nestedTw), reg("index.js", "export default {}")),
	} {
		if cfg, err := BundleConfig(b); !errors.Is(err, errNoTwConfig) {
			t.Errorf("%s: BundleConfig = %+v, %v; want errNoTwConfig", name, cfg, err)
		}
	}
	refused := map[string][]byte{"escaping path": tarOf(t, reg("../tailworks.jsonc", nestedTw))}
	for _, c := range unreadableTw {
		refused[c.name] = makeBundle(t, map[string]string{"tailworks.jsonc": c.tw})
	}
	for name, b := range refused {
		if cfg, err := BundleConfig(b); err == nil || errors.Is(err, errNoTwConfig) {
			t.Errorf("%s: BundleConfig = %+v, %v; want an error other than errNoTwConfig", name, cfg, err)
		}
	}
}

// TestDeployAndDryRunAgreeOnTwConfig (#1089): the deploy and its dry run
// (POST /v1/deployments?dryRun=true) give the same answer for the same
// bundle. A tailworks.jsonc that can't be read is 400 bad_bundle naming
// the file from both, with or without namespaces, and nothing is assigned.
// A bundle without tailworks.jsonc passes both when the request names its
// namespaces, and is refused by both when it doesn't.
func TestDeployAndDryRunAgreeOnTwConfig(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	c, h1 := e.c, e.asHost("h1")
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 100, "tiers": []string{"process"}}, nil)
	ns := []ClassConfig{{Class: "A", Tags: []string{"tag:ttest"}}}
	// body is a deploy of a bundle with tw as its tailworks.jsonc (none
	// when tw is nil), naming namespaces when they are given.
	body := func(tw *string, namespaces []ClassConfig) map[string]any {
		files := map[string]string{"wrangler.jsonc": `{"main":"index.js"}`, "index.js": "export default {}"}
		if tw != nil {
			files["tailworks.jsonc"] = *tw
		}
		b := map[string]any{"tenantID": tn.TenantID, "workload": "support", "bundle": makeBundle(t, files)}
		if namespaces != nil {
			b["namespaces"] = namespaces
		}
		return b
	}
	const dryRun, deploy = "/v1/deployments?dryRun=true", "/v1/deployments"

	for _, tc := range unreadableTw {
		_, perr := ParseTwConfig([]byte(tc.tw))
		if perr == nil || !strings.HasPrefix(perr.Error(), "tailworks.jsonc: ") {
			t.Fatalf("%s: ParseTwConfig: %v; want an error naming tailworks.jsonc", tc.name, perr)
		}
		for _, names := range [][]ClassConfig{ns, nil} {
			for _, path := range []string{dryRun, deploy} {
				r := c.fail("POST", path, body(&tc.tw, names), 400, "bad_bundle")
				if m, _ := r["message"].(string); m != perr.Error() {
					t.Errorf("POST %s, tailworks.jsonc %s, namespaces %v: message %q, want %q", path, tc.name, names, m, perr.Error())
				}
			}
		}
	}
	var as []Assignment
	h1.items("/v1/hosts/h1/assignments", &as)
	if len(as) != 0 {
		t.Fatalf("a refused deploy was assigned: %+v", as)
	}

	// No tailworks.jsonc: the namespaces stand in for its classes, for both.
	var pf PreflightResult
	c.ok("POST", dryRun, body(nil, ns), &pf)
	if !slices.Equal(pf.SrcTags, []string{"tag:ttest"}) {
		t.Errorf("dry run without tailworks.jsonc, with namespaces: %+v", pf)
	}
	var dep DeployResponse
	c.ok("POST", deploy, body(nil, ns), &dep)
	if dep.Host != "h1" {
		t.Fatalf("deploy without tailworks.jsonc, with namespaces: %+v", dep)
	}
	// Without namespaces either, there are no classes: refused by both.
	for _, path := range []string{dryRun, deploy} {
		r := c.fail("POST", path, body(nil, nil), 400, "bad_bundle")
		if m, _ := r["message"].(string); m != errNoTwConfig.Error() {
			t.Errorf("POST %s without tailworks.jsonc or namespaces: message %q, want %q", path, m, errNoTwConfig)
		}
	}
}
