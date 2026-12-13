package mgmt

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
)

// mgmt reads a bundle's tailworks.jsonc and wrangler.jsonc only through
// hostd's JSONC reader (standardJSON, which is bundle.StandardJSON), so it
// refuses what hostd refuses, before hujson parses it (#1062). hujson's
// parser recurses once per nesting level, and a goroutine whose stack
// passes 1 GiB dies with a fatal error, not a panic: a tailworks.jsonc of a
// million '[' took down the mgmt replica that read it at the deploy.

// jsoncTw and jsoncWrangler are configs from which each mgmt reader of that
// file gets something (a Node app's tags and node.crons; wrangler's crons,
// queues, services, Workflows, containers and placement), so a reader that
// still parsed them past a bound would show it.
const (
	jsoncTw       = `{"runtime":"node","main":"s.mjs","tailnet":{"tags":["tag:w"]},"node":{"crons":[{"path":"/c","schedule":"0 3 * * *"}]}}`
	jsoncWrangler = `{"main":"index.js","triggers":{"crons":["0 * * * *"]},"queues":{"producers":[{"binding":"Q","queue":"jobs"}]},"services":[{"binding":"S","service":"other"}],"workflows":[{"name":"refund","binding":"REFUND","class_name":"Refund"}],"containers":[{"class_name":"Box","image":"ghcr.io/x/y:1"}],"placement":{"host":"h9"}}`
)

// withBrackets is the JSON object doc with a "pad" member of empty arrays
// that brings its '[' and '{' bytes to n, three levels deep: valid JSON
// that hujson and encoding/json read, refused for its bracket count alone.
func withBrackets(doc string, n int) string {
	k := n - strings.Count(doc, "[") - strings.Count(doc, "{") - 1
	return doc[:len(doc)-1] + `,"pad":[` + strings.Repeat("[],", k-1) + "[]]}"
}

// withSize is doc after a comment that makes it n bytes: valid JSONC,
// refused for its size alone.
func withSize(doc string, n int) string {
	return "//" + strings.Repeat(" ", n-len(doc)-3) + "\n" + doc
}

// overBounds is doc past hostd's bounds, each with the error hostd's reader
// refuses it with.
func overBounds(doc string) []struct{ name, body, want string } {
	return []struct{ name, body, want string }{
		{"a million '['", strings.Repeat("[", 1_000_000), "1000000 '[' and '{' characters (at most 100000): nested too deeply for a config file"},
		{"200000 '['", strings.Repeat("[", 200_000), "200000 '[' and '{' characters (at most 100000): nested too deeply for a config file"},
		{"100001 brackets, shallow", withBrackets(doc, 100_001), "100001 '[' and '{' characters (at most 100000): nested too deeply for a config file"},
		{"one byte over MaxJSONC", withSize(doc, bundle.MaxJSONC+1), "1048577 bytes: a JSONC config file is at most 1024 KiB"},
	}
}

// withinBounds is doc with comments and trailing commas, and at hostd's
// bounds: every reader reads it.
func withinBounds(doc string) map[string]string {
	return map[string]string{
		"JSONC":           "// config\n" + strings.Replace(doc[:len(doc)-1], "]", ", /* trailing */ ]", 1) + ",\n}\n",
		"100000 brackets": withBrackets(doc, 100_000),
		"MaxJSONC bytes":  withSize(doc, bundle.MaxJSONC),
	}
}

func packJSONC(t *testing.T, tw, wrangler string) []byte {
	return makeBundle(t, map[string]string{"tailworks.jsonc": tw, "wrangler.jsonc": wrangler, "index.js": "export default {}", "s.mjs": "1"})
}

// TestBundleReadersBoundJSONC (#1062): every mgmt reader of a bundle config
// refuses one past hostd's bounds with hostd's error and the file's name,
// without parsing it, and still reads one with comments and trailing
// commas, or at the bounds.
func TestBundleReadersBoundJSONC(t *testing.T) {
	t.Parallel()
	const plainTw = `{"tailnet":{"tags":["tag:w"]}}`
	const plainWrangler = `{"main":"index.js"}`
	refusedWith := func(err error, want string) bool { return err != nil && err.Error() == want }

	for _, c := range overBounds(jsoncTw) {
		if _, err := bundle.StandardJSON([]byte(c.body)); !refusedWith(err, c.want) {
			t.Fatalf("tailworks.jsonc %s: hostd's reader: %v, want %s", c.name, err, c.want)
		}
		want := "tailworks.jsonc: " + c.want
		b := packJSONC(t, c.body, plainWrangler)
		if _, err := ParseTwConfig([]byte(c.body)); !refusedWith(err, want) {
			t.Errorf("tailworks.jsonc %s: ParseTwConfig: %v, want %s", c.name, err, want)
		}
		if _, err := BundleConfig(b); !refusedWith(err, want) {
			t.Errorf("tailworks.jsonc %s: BundleConfig: %v, want %s", c.name, err, want)
		}
		if _, err := BundleContainers(b); !refusedWith(err, want) {
			t.Errorf("tailworks.jsonc %s: BundleContainers: %v, want %s", c.name, err, want)
		}
		if st, why := BundleStateful(b); !st || why != "tailworks.jsonc unreadable" {
			t.Errorf("tailworks.jsonc %s: BundleStateful = %v (%s), want stateful, unreadable", c.name, st, why)
		}
		// Not read here: BundleConfig reports it.
		if crons, ok, err := bundleNodeCrons(map[string][]byte{"tailworks.jsonc": []byte(c.body)}); ok || err != nil {
			t.Errorf("tailworks.jsonc %s: bundleNodeCrons = %q, %v, %v; want not read", c.name, crons, ok, err)
		}
	}
	for _, c := range overBounds(jsoncWrangler) {
		want := "wrangler.jsonc: " + c.want
		b := packJSONC(t, plainTw, c.body)
		if _, err := BundleCrons(b); !refusedWith(err, want) {
			t.Errorf("wrangler.jsonc %s: BundleCrons: %v, want %s", c.name, err, want)
		}
		if _, err := BundleQueues(b); !refusedWith(err, want) {
			t.Errorf("wrangler.jsonc %s: BundleQueues: %v, want %s", c.name, err, want)
		}
		if _, err := BundleServices(b); !refusedWith(err, want) {
			t.Errorf("wrangler.jsonc %s: BundleServices: %v, want %s", c.name, err, want)
		}
		if _, err := BundleContainers(b); !refusedWith(err, want) {
			t.Errorf("wrangler.jsonc %s: BundleContainers: %v, want %s", c.name, err, want)
		}
		if st, why := BundleStateful(b); !st || why != "wrangler.jsonc unreadable" {
			t.Errorf("wrangler.jsonc %s: BundleStateful = %v (%s), want stateful, unreadable", c.name, st, why)
		}
		if wfs := BundleWorkflows(b); wfs != nil {
			t.Errorf("wrangler.jsonc %s: BundleWorkflows = %q, want none", c.name, wfs)
		}
		var cfg TwConfig
		if bundlePlacement(b, &cfg); cfg.Placement.Host != "" {
			t.Errorf("wrangler.jsonc %s: bundlePlacement read host %q", c.name, cfg.Placement.Host)
		}
	}

	for name, tw := range withinBounds(jsoncTw) {
		cfg, err := BundleConfig(packJSONC(t, tw, plainWrangler))
		if err != nil || cfg.Runtime != "node" || !slices.Equal(cfg.Tailnet.Tags, []string{"tag:w"}) {
			t.Errorf("tailworks.jsonc %s: BundleConfig = %+v, %v", name, cfg, err)
		}
		if crons, ok, err := bundleNodeCrons(map[string][]byte{"tailworks.jsonc": []byte(tw)}); !ok || err != nil || !slices.Equal(crons, []string{"0 3 * * *"}) {
			t.Errorf("tailworks.jsonc %s: bundleNodeCrons = %q, %v, %v", name, crons, ok, err)
		}
	}
	for name, wr := range withinBounds(jsoncWrangler) {
		b := packJSONC(t, plainTw, wr)
		if crons, err := BundleCrons(b); err != nil || !slices.Equal(crons, []string{"0 * * * *"}) {
			t.Errorf("wrangler.jsonc %s: BundleCrons = %q, %v", name, crons, err)
		}
		if q, err := BundleQueues(b); err != nil || q.Empty() {
			t.Errorf("wrangler.jsonc %s: BundleQueues = %+v, %v", name, q, err)
		}
		if bs, err := BundleServices(b); err != nil || len(bs) != 1 {
			t.Errorf("wrangler.jsonc %s: BundleServices = %+v, %v", name, bs, err)
		}
		if ctrs, err := BundleContainers(b); err != nil || len(ctrs) != 1 || ctrs[0].Class != "Box" {
			t.Errorf("wrangler.jsonc %s: BundleContainers = %+v, %v", name, ctrs, err)
		}
		if st, why := BundleStateful(b); !st || why != "Durable Object classes workflow refund" {
			t.Errorf("wrangler.jsonc %s: BundleStateful = %v (%s)", name, st, why)
		}
		if wfs := BundleWorkflows(b); !slices.Equal(wfs, []string{"refund"}) {
			t.Errorf("wrangler.jsonc %s: BundleWorkflows = %q", name, wfs)
		}
		var cfg TwConfig
		if bundlePlacement(b, &cfg); cfg.Placement.Host != "h9" {
			t.Errorf("wrangler.jsonc %s: bundlePlacement host %q, want h9", name, cfg.Placement.Host)
		}
	}
}

// TestAPIDeployRefusesUnboundedJSONC (#1062): a deploy, or a dry run, whose
// wrangler.jsonc or tailworks.jsonc is past hostd's bounds is refused with
// 400 bad_bundle naming the file and the bound, and nothing is assigned. A
// tailworks.jsonc of a million '[' used to kill mgmt here. A config with
// comments and trailing commas still deploys.
func TestAPIDeployRefusesUnboundedJSONC(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	c, h1 := e.c, e.asHost("h1")
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 100, "tiers": []string{"process"}}, nil)
	const wrangler = "{\n  // the worker\n  \"main\": \"index.js\",\n  /* hourly */ \"triggers\": { \"crons\": [\"0 * * * *\",] },\n}\n"
	for _, tc := range []struct{ file, body, want string }{
		{"wrangler.jsonc", strings.Repeat("[", 200_000), "wrangler.jsonc: 200000 '[' and '{' characters (at most 100000)"},
		{"tailworks.jsonc", strings.Repeat("[", 1_000_000), "tailworks.jsonc: 1000000 '[' and '{' characters (at most 100000)"},
		{"tailworks.jsonc", withSize(testTwJSONC, bundle.MaxJSONC+1), "tailworks.jsonc: 1048577 bytes: a JSONC config file is at most 1024 KiB"},
	} {
		files := map[string]string{"tailworks.jsonc": testTwJSONC, "wrangler.jsonc": wrangler, "index.js": "export default {}"}
		files[tc.file] = tc.body
		body := map[string]any{"tenantID": tn.TenantID, "workload": "support", "bundle": makeBundle(t, files)}
		for _, path := range []string{"/v1/deployments", "/v1/deployments?dryRun=true"} {
			r := c.fail("POST", path, body, 400, "bad_bundle")
			if m, _ := r["message"].(string); !strings.Contains(m, tc.want) {
				t.Errorf("POST %s, %s of %d bytes: message %q, want %q", path, tc.file, len(tc.body), m, tc.want)
			}
		}
	}
	// A request that names its namespaces needs no classes from
	// tailworks.jsonc, but the deploy still reads the file (containers) and
	// refuses it. The dry run skips an unreadable tailworks.jsonc when
	// namespaces are given, as it does for a syntax error; it must not fail
	// with a 5xx either.
	ns := map[string]any{"tenantID": tn.TenantID, "workload": "support", "namespaces": []ClassConfig{{Class: "A", Tags: []string{"tag:ttest"}}},
		"bundle": makeBundle(t, map[string]string{"tailworks.jsonc": strings.Repeat("[", 1_000_000), "wrangler.jsonc": wrangler, "index.js": "export default {}"})}
	r := c.fail("POST", "/v1/deployments", ns, 400, "bad_bundle")
	if m, _ := r["message"].(string); !strings.Contains(m, "tailworks.jsonc: 1000000 '[' and '{' characters (at most 100000)") {
		t.Errorf("POST /v1/deployments with namespaces: message %q", m)
	}
	if st, eb := c.do("POST", "/v1/deployments?dryRun=true", ns, nil); st >= 500 {
		t.Errorf("POST /v1/deployments?dryRun=true with namespaces: %d %v", st, eb)
	}
	var as []Assignment
	h1.items("/v1/hosts/h1/assignments", &as)
	if len(as) != 0 {
		t.Fatalf("a refused deploy was assigned: %+v", as)
	}

	// testTwJSONC has a comment and trailing commas too.
	body := map[string]any{"tenantID": tn.TenantID, "workload": "support",
		"bundle": makeBundle(t, map[string]string{"tailworks.jsonc": testTwJSONC, "wrangler.jsonc": wrangler, "index.js": "export default {}"})}
	var dep DeployResponse
	c.ok("POST", "/v1/deployments", body, &dep)
	if dep.Host != "h1" {
		t.Fatalf("a JSONC config with comments and trailing commas: %+v", dep)
	}
}

// TestOnlyPolicyImportsHujson (#1062): mgmt parses bundle configs only with
// standardJSON, so no reader skips hostd's bounds. bundleNodeCrons (#973)
// came after the issue listed the unbounded sites, with a hujson call of
// its own; this keeps the next one out. policy.go parses the tailnet
// policy, which comes from the control server, not from a bundle.
func TestOnlyPolicyImportsHujson(t *testing.T) {
	t.Parallel()
	names, err := filepath.Glob("*.go")
	if err != nil || len(names) == 0 {
		t.Fatalf("glob: %q, %v", names, err)
	}
	fset := token.NewFileSet()
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") || name == "policy.go" {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if imp.Path.Value == `"github.com/tailscale/hujson"` {
				t.Errorf("%s imports hujson: read a bundle's tailworks.jsonc or wrangler.jsonc with standardJSON (hostd's bounded reader, #1062)", name)
			}
		}
	}
}
