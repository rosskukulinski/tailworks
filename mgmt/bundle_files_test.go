package mgmt

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
)

// tarOf writes headers (with body for regular files) as a tar.
func tarOf(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		h := e.h
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(e.body))
		}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if e.body != "" {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type tarEntry struct {
	h    tar.Header
	body string
}

func reg(name, body string) tarEntry {
	return tarEntry{tar.Header{Name: name, Typeflag: tar.TypeReg}, body}
}

// gz gzips a bundle, which the API once allowed ("optionally gzipped") and
// now refuses (#1006).
func gz(b []byte) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write(b)
	zw.Close()
	return buf.Bytes()
}

const nestedTw = `{"tier":"microvm","tailnet":{"objects":{"A":{"tags":["tag:a"]}}}}`
const nestedWrangler = `{"triggers":{"crons":["0 0 * * *"]},"durable_objects":{"bindings":[{"name":"A","class_name":"A"}]}}`

// TestBundleFilesReadRootOnly (#1005): mgmt reads the config hostd reads,
// the root tailworks.jsonc / wrangler.jsonc, not a same-named file deeper in
// the tar. A bundle whose only config is under app/ has none, for both.
func TestBundleFilesReadRootOnly(t *testing.T) {
	t.Parallel()
	b := tarOf(t, reg("app/tailworks.jsonc", nestedTw), reg("app/wrangler.jsonc", nestedWrangler))
	files, err := bundle.Unpack(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bundle.Parse(files); err == nil {
		t.Fatal("hostd parsed a bundle with no root config")
	}
	if cfg, err := BundleConfig(b); err == nil || !strings.Contains(err.Error(), "no tailworks.jsonc") {
		t.Fatalf("BundleConfig = %+v, %v; want no tailworks.jsonc", cfg, err)
	}
	if crons, err := BundleCrons(b); err != nil || len(crons) != 0 {
		t.Fatalf("BundleCrons = %q, %v; want none", crons, err)
	}
	if st, why := BundleStateful(b); st {
		t.Fatalf("BundleStateful = true (%s); app/ configs are not read", why)
	}

	// With root configs too, the root ones win, whatever the order.
	root := `{"tailnet":{"tags":["tag:w"]}}`
	b = tarOf(t, reg("app/tailworks.jsonc", nestedTw), reg("./tailworks.jsonc", root))
	cfg, err := BundleConfig(b)
	if err != nil || cfg.Tier != "" || len(cfg.Tailnet.Tags) != 1 {
		t.Fatalf("BundleConfig = %+v, %v; want the root tailworks.jsonc", cfg, err)
	}
}

// TestBundleFilesRefuseWhatUnpackRefuses (#1005): a tar hostd's Unpack
// refuses is an error for every mgmt reader, so the deploy is refused with
// bad_bundle instead of being placed and failing on every host.
func TestBundleFilesRefuseWhatUnpackRefuses(t *testing.T) {
	t.Parallel()
	tw := `{"tailnet":{"tags":["tag:w"]}}`
	for name, b := range map[string][]byte{
		"escaping path": tarOf(t, reg("../tailworks.jsonc", tw), reg("./wrangler.jsonc", nestedWrangler)),
		"absolute path": tarOf(t, reg("tailworks.jsonc", tw), reg("/etc/x", "x")),
		"backslash":     tarOf(t, reg("tailworks.jsonc", tw), reg(`a\b`, "x")),
		"control byte":  tarOf(t, reg("tailworks.jsonc", tw), reg("a\nb", "x")),
		"symlink":       tarOf(t, reg("tailworks.jsonc", tw), tarEntry{tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}, ""}),
		"hard link":     tarOf(t, reg("tailworks.jsonc", tw), tarEntry{tar.Header{Name: "link", Typeflag: tar.TypeLink, Linkname: "tailworks.jsonc"}, ""}),
		"gzipped":       gz(tarOf(t, reg("tailworks.jsonc", tw), reg("wrangler.jsonc", nestedWrangler))),
	} {
		if _, err := bundle.Unpack(b); err == nil {
			t.Errorf("%s: hostd's Unpack accepted it; the test input is wrong", name)
			continue
		}
		if _, err := BundleConfig(b); err == nil {
			t.Errorf("%s: BundleConfig accepted it", name)
		}
		if _, err := BundleCrons(b); err == nil {
			t.Errorf("%s: BundleCrons accepted it", name)
		}
		if _, err := BundleContainers(b); err == nil {
			t.Errorf("%s: BundleContainers accepted it", name)
		}
		if st, _ := BundleStateful(b); !st {
			t.Errorf("%s: BundleStateful = false for an unreadable bundle", name)
		}
	}
}

// TestAPIDeployRefusesEscapingBundle (#1005): a ../tailworks.jsonc entry is
// refused at deploy with 400 bad_bundle, before anything is assigned.
func TestAPIDeployRefusesEscapingBundle(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	c, h1 := e.c, e.asHost("h1")
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 100, "tiers": []string{"process"}}, nil)
	bad := tarOf(t, reg("../tailworks.jsonc", testTwJSONC), reg("./wrangler.jsonc", `{"main":"index.js"}`), reg("index.js", "export default {}"))
	body := map[string]any{"tenantID": tn.TenantID, "workload": "support", "bundle": bad}
	r := c.fail("POST", "/v1/deployments", body, 400, "bad_bundle")
	if m, _ := r["message"].(string); !strings.Contains(m, "unsafe path") {
		t.Fatalf("message %v", r)
	}
	c.fail("POST", "/v1/deployments?dryRun=true", body, 400, "bad_bundle")
	var as []Assignment
	h1.items("/v1/hosts/h1/assignments", &as)
	if len(as) != 0 {
		t.Fatalf("a refused deploy was assigned: %+v", as)
	}
}

// TestAPIDeployRefusesGzippedBundle (#1006): a bundle is a plain tar. A
// gzipped upload, which no host can unpack, is refused at deploy and dry
// run with 400 bad_bundle naming gzip, before anything is assigned. mgmt
// used to gunzip it, accept the deploy, and every host failed it. The same
// tar uncompressed deploys.
func TestAPIDeployRefusesGzippedBundle(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	c, h1 := e.c, e.asHost("h1")
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 100, "tiers": []string{"process"}}, nil)
	plain := makeBundle(t, map[string]string{"tailworks.jsonc": testTwJSONC, "wrangler.jsonc": `{"main":"index.js"}`, "index.js": "export default {}"})
	body := map[string]any{"tenantID": tn.TenantID, "workload": "support", "bundle": gz(plain)}
	r := c.fail("POST", "/v1/deployments", body, 400, "bad_bundle")
	if m, _ := r["message"].(string); !strings.Contains(m, "gzip") || !strings.Contains(m, "plain tar") {
		t.Fatalf("message %v", r)
	}
	c.fail("POST", "/v1/deployments?dryRun=true", body, 400, "bad_bundle")
	var as []Assignment
	h1.items("/v1/hosts/h1/assignments", &as)
	if len(as) != 0 {
		t.Fatalf("a refused deploy was assigned: %+v", as)
	}
	body["bundle"] = plain
	var dep DeployResponse
	c.ok("POST", "/v1/deployments", body, &dep)
	if dep.Host != "h1" {
		t.Fatalf("the same tar uncompressed: %+v", dep)
	}
}
