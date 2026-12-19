package hostd_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/netd"
	"tailscale.com/client/local"
)

// pubCertApp is a Worker that answers with its version, with public
// routes (/hook/*) or without.
func pubCertApp(ver string, public bool) map[string][]byte {
	pub := ""
	if public {
		pub = `"public": {"routes": ["/hook/*"]}, `
	}
	return map[string][]byte{
		"wrangler.jsonc":  []byte(`{"name": "pubcert", "main": "index.js", "compatibility_date": "2026-04-01"}`),
		"index.js":        []byte(`export default { fetch() { return Response.json({ ver: "` + ver + `" }); } };`),
		"tailworks.jsonc": []byte(`{"name": "pubcert", ` + pub + `"tailnet": {"tags": ["tag:ttest"]}}`),
	}
}

// waitDeployment polls mgmt's view of deployment id, the one tw deploy
// reads, until the host has reported it active or failed.
func waitDeployment(t *testing.T, e *hostdtest.Env, id string) mgmtapi.DeployResponse {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for {
		var d mgmtapi.DeployResponse
		if err := e.Mgmt.Do(context.Background(), "GET", "/v1/deployments/"+id, nil, &d); err != nil {
			t.Fatal(err)
		}
		if d.Status == "active" || d.Status == "failed" {
			return d
		}
		if time.Now().After(deadline) {
			t.Fatalf("deployment %s is still %q after 90s", id, d.Status)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestPublicHTTPSRequired (ADR-029 D6 step 3, #1119): on a tailnet that
// issues no HTTPS certificates, a deploy with public routes fails with
// https_required (and the fix) before it replaces the active deployment,
// which keeps serving, and no public node starts. Once the tailnet has
// certificates, the same app deploys again and its public node serves, as
// before. testcontrol reports a certificate domain for every node, so
// netd's own check passes there (the public suite runs on it); the
// tailnet's certificates are switched here through the test seam.
func TestPublicHTTPSRequired(t *testing.T) {
	t.Parallel()
	cert, _ := testCert(t)
	var certs atomic.Bool  // the tailnet issues HTTPS certificates
	var asked atomic.Int32 // how often a deploy asked
	ff := &fakeFunnel{addrs: map[string]string{}, src: netip.MustParseAddrPort("203.0.113.8:40000")}
	s := startSuiteCapsOpts(t, fakemgmt.Config{}, nil, func(o *hostdtest.Options) {
		o.PublicListen = ff.listen
		o.TailnetHTTPSCert = func(context.Context, *local.Client, string) (func(*tls.ClientHelloInfo) (*tls.Certificate, error), error) {
			asked.Add(1)
			if !certs.Load() {
				return nil, &netd.Error{Code: netd.CodeTailnetHTTPSUnavailable, Detail: "this tailnet issues no HTTPS certificates"}
			}
			return func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return cert, nil }, nil
		}
	})
	e := s.e

	// Without public routes nothing asks: the app deploys and serves.
	d1 := e.DeployFiles(pubCertApp("v1", false), "pubcert")
	wl := e.WaitActive("pubcert", d1, 90*time.Second)
	s.waitPeer(wl.IP)
	if code, m := s.getJSON("http://" + wl.IP + "/"); code != 200 || m["ver"] != "v1" {
		t.Fatalf("v1: %d %v", code, m)
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("a deploy without public routes asked about certificates %d times", n)
	}

	// With public routes, on a tailnet without certificates: the
	// deployment fails with https_required and the fix, which tw deploy
	// prints as the detail of deploy_failed.
	d2 := e.DeployFiles(pubCertApp("v2", true), "pubcert")
	d := waitDeployment(t, e, d2)
	if d.Status != "failed" || !strings.HasPrefix(d.Error, "https_required: ") ||
		!strings.Contains(d.Error, "enable HTTPS Certificates in the admin console (DNS page; MagicDNS must be on too)") || !strings.Contains(d.Error, `remove "public"`) {
		t.Fatalf("public deploy on a tailnet without certificates: %s %q; want failed with https_required and its fix", d.Status, d.Error)
	}
	if asked.Load() == 0 {
		t.Fatal("the public deploy never asked about the tailnet's certificates")
	}
	// The active deployment keeps serving, and no public node started: not
	// even from an assignment sync that ran while v2 was starting (#1143,
	// TestPublicRefusedSync makes that sync happen).
	if code, m := s.getJSON("http://" + wl.IP + "/"); code != 200 || m["ver"] != "v1" {
		t.Fatalf("the active deployment after the refused one: %d %v; want v1 serving", code, m)
	}
	for _, w := range e.Host.Status().Workloads {
		if w.Workload == "pubcert" && w.DeploymentID != d1 {
			t.Fatalf("host status after the refusal: %+v; want %s still the active deployment", w, d1)
		}
	}
	for _, o := range e.Host.Status().Objects {
		if o.Workload == "pubcert" && o.Class == mgmtapi.PublicNamespace {
			t.Fatalf("the refused deployment started a public node: %+v", o)
		}
	}

	// HTTPS certificates turned on, deployed again: the deployment goes
	// active and its public node serves.
	certs.Store(true)
	d3 := e.DeployFiles(pubCertApp("v3", true), "pubcert")
	if d := waitDeployment(t, e, d3); d.Status != "active" {
		t.Fatalf("public deploy on a tailnet with certificates: %s %q", d.Status, d.Error)
	}
	e.WaitActive("pubcert", d3, 90*time.Second)
	var ps *hostd.PublicStatus
	// The public node joins the tailnet (a real tsnet node): a generous
	// deadline for a loaded runner.
	deadline := time.Now().Add(90 * time.Second)
	for {
		ps = publicStatus(e, "pubcert")
		if ps != nil && ps.Status == "ready" && ff.addr(ps.Hostname) != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("public node not ready after 90s: %+v", ps)
		}
		time.Sleep(100 * time.Millisecond)
	}
	req, _ := http.NewRequest("GET", "http://"+ff.addr(ps.Hostname)+"/hook/x", nil)
	req.Host = "pubcert.ttest.ts.net"
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("public request: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var m map[string]any
	if resp.StatusCode != 200 || json.Unmarshal(b, &m) != nil || m["ver"] != "v3" {
		t.Fatalf("public request: %d %s; want v3", resp.StatusCode, b)
	}
}
