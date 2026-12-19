package hostd_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"sync"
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

// TestPublicRefusedSync (#1143): an assignment sync that runs while a
// deployment with public routes is starting, or after it was refused
// (https_required), applies nothing of that deployment's public spec: the
// active deployment (v1, no public routes) keeps what it serves, no public
// node starts, and the refused deployment isn't deployed again (nor asks
// about certificates again) on later syncs.
//
// The certificate check blocks on its first call until the test has run a
// sync, so the sync lands deterministically while d2 is "starting".
func TestPublicRefusedSync(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	inCheck := make(chan struct{})
	proceed := make(chan struct{})
	var once sync.Once
	s := startSuiteCapsOpts(t, fakemgmt.Config{}, nil, func(o *hostdtest.Options) {
		o.PublicListen = (&fakeFunnel{addrs: map[string]string{}}).listen
		o.TailnetHTTPSCert = func(context.Context, *local.Client, string) (func(*tls.ClientHelloInfo) (*tls.Certificate, error), error) {
			asked.Add(1)
			once.Do(func() {
				close(inCheck)
				<-proceed
			})
			return nil, &netd.Error{Code: netd.CodeTailnetHTTPSUnavailable, Detail: "this tailnet issues no HTTPS certificates"}
		}
	})
	e := s.e
	ctx := context.Background()

	d1 := e.DeployFiles(pubCertApp("v1", false), "pubcert")
	wl := e.WaitActive("pubcert", d1, 90*time.Second)
	s.waitPeer(wl.IP)

	noPublic := func(when string) {
		t.Helper()
		st := e.Host.Status()
		for _, o := range st.Objects {
			if o.Workload == "pubcert" && o.Class == mgmtapi.PublicNamespace {
				t.Fatalf("%s: a public node for pubcert: %+v", when, o)
			}
		}
		for _, w := range st.Workloads {
			if w.Workload == "pubcert" && w.Public != nil {
				t.Fatalf("%s: pubcert reports public routes %+v; the active deployment %s has none", when, *w.Public, d1)
			}
		}
	}

	d2 := e.DeployFiles(pubCertApp("v2", true), "pubcert")
	select {
	case <-inCheck:
	case <-time.After(90 * time.Second):
		t.Fatal("the public deploy never asked about the tailnet's certificates")
	}
	// d2 is starting (its certificate check is blocked): a sync now.
	if n, err := e.Host.SyncPublicNow(ctx); err != nil || n != 0 {
		close(proceed)
		t.Fatalf("sync while d2 starts: %d deploys, %v; want none", n, err)
	}
	noPublic("a sync while the public deployment starts")
	close(proceed)

	if d := waitDeployment(t, e, d2); d.Status != "failed" {
		t.Fatalf("d2: %s %q; want failed (https_required)", d.Status, d.Error)
	}
	n0 := asked.Load()
	for i := range 3 {
		n, err := e.Host.SyncPublicNow(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("sync %d after the refusal re-deployed d2 (%d deploys)", i, n)
		}
		noPublic("a sync after the refusal")
	}
	if n := asked.Load(); n != n0 {
		t.Fatalf("syncs after the refusal asked about certificates %d more times", n-n0)
	}
	if code, m := s.getJSON("http://" + wl.IP + "/"); code != 200 || m["ver"] != "v1" {
		t.Fatalf("after the refused deployment: %d %v; want v1 serving", code, m)
	}
}

// TestPublicFailedSyncKeepsIngress (#1143): the other half. The active
// deployment (v1) serves public routes; d2 has none and fails (tailnet.https
// on a tailnet that has stopped issuing certificates). A sync must not
// apply d2's "no public routes" to v1: its public listener stays open and
// keeps serving v1.
func TestPublicFailedSyncKeepsIngress(t *testing.T) {
	t.Parallel()
	cert, _ := testCert(t)
	var certs atomic.Bool
	certs.Store(true)
	ff := &fakeFunnel{addrs: map[string]string{}}
	s := startSuiteCapsOpts(t, fakemgmt.Config{}, nil, func(o *hostdtest.Options) {
		o.PublicListen = ff.listen
		o.TailnetHTTPSCert = func(context.Context, *local.Client, string) (func(*tls.ClientHelloInfo) (*tls.Certificate, error), error) {
			if !certs.Load() {
				return nil, &netd.Error{Code: netd.CodeTailnetHTTPSUnavailable, Detail: "this tailnet issues no HTTPS certificates"}
			}
			return func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return cert, nil }, nil
		}
	})
	e := s.e
	ctx := context.Background()

	d1 := e.DeployFiles(pubCertApp("v1", true), "pubcert")
	e.WaitActive("pubcert", d1, 90*time.Second)
	// The public node joins the tailnet (a real tsnet node): a generous
	// deadline for a loaded runner.
	var ps *hostd.PublicStatus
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
	public := func(when string) {
		t.Helper()
		req, _ := http.NewRequest("GET", "http://"+ff.addr(ps.Hostname)+"/hook/x", nil)
		req.Host = "pubcert.ttest.ts.net"
		resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
		if err != nil {
			t.Fatalf("%s: public request: %v", when, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var m map[string]any
		if resp.StatusCode != 200 || json.Unmarshal(b, &m) != nil || m["ver"] != "v1" {
			t.Fatalf("%s: public request: %d %s; want v1", when, resp.StatusCode, b)
		}
	}
	public("v1 active")

	// d2: no public routes, tailnet.https on a tailnet without certificates.
	certs.Store(false)
	d2 := e.DeployFiles(map[string][]byte{
		"wrangler.jsonc":  []byte(`{"name": "pubcert", "main": "index.js", "compatibility_date": "2026-04-01"}`),
		"index.js":        []byte(`export default { fetch() { return Response.json({ ver: "v2" }); } };`),
		"tailworks.jsonc": []byte(`{"name": "pubcert", "tailnet": {"tags": ["tag:ttest"], "https": true}}`),
	}, "pubcert")
	if d := waitDeployment(t, e, d2); d.Status != "failed" {
		t.Fatalf("d2: %s %q; want failed (tailnet_https_unavailable)", d.Status, d.Error)
	}
	if n, err := e.Host.SyncPublicNow(ctx); err != nil || n != 0 {
		t.Fatalf("sync after d2 failed: %d deploys, %v; want none", n, err)
	}
	if p := publicStatus(e, "pubcert"); p == nil || !p.Exposed {
		t.Fatalf("after a sync with the failed d2 (no public routes) assigned: public %+v; want v1's, exposed", p)
	}
	public("after a sync with the failed d2 assigned")
}
