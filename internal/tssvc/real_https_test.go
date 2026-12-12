//go:build e2ereal

// Issue #749 step 0 on a real tailnet: can a tsnet node that hosts a
// Tailscale Service get the certificate for the Service's FQDN
// (<svc>.<tailnet>.ts.net) from its own LocalAPI, and terminate TLS on the
// VIP's :443 itself, while tssvc keeps intercepting the VIP (an empty
// serve-config handler, no serve TLS)? The backend must still see the
// caller's real identity (WhoIs on RemoteAddr).
//
//	make e2e-svc   (runs TestRealService and TestRealServiceHTTPS)
//
// Same tailnet setup as TestRealService, plus a grant tag:ttest →
// svc:ttest-tssvc tcp:443, which the test adds itself (policy.ApplyRetry:
// additive, validated, If-Match; the previous policy is saved next to the
// API key file).
package tssvc_test

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/internal/acmecache"
	"github.com/rosskukulinski/tailworks/internal/policy"
	"github.com/rosskukulinski/tailworks/internal/tsapi"
	"github.com/rosskukulinski/tailworks/internal/tssvc"
	"tailscale.com/tsnet"
)

func TestRealServiceHTTPS(t *testing.T) {
	keyFile, tailnet := os.Getenv("TW_E2E_API_KEY_FILE"), os.Getenv("TW_E2E_TAILNET")
	if keyFile == "" || tailnet == "" {
		t.Skip("TW_E2E_API_KEY_FILE / TW_E2E_TAILNET not set")
	}
	// TW_E2E_SKIP_SVC_HTTPS: release.yml sets it while the Service name's
	// Let's Encrypt limit (5 certificates a week for one name) blocks this
	// test (#831, #853).
	if os.Getenv("TW_E2E_SKIP_SVC_HTTPS") != "" {
		t.Skip("TW_E2E_SKIP_SVC_HTTPS set: Let's Encrypt limit for the Service name (#853)")
	}
	if !allowedTailnets[tailnet] {
		t.Fatalf("refusing to run against tailnet %q", tailnet)
	}
	apiKey, err := tsapi.LoadEnvFile(keyFile, "TS_API_KEY")
	if err != nil {
		t.Fatal(err)
	}
	api := &tsapi.Client{Tailnet: tailnet, APIKey: apiKey}
	tracker := tsapi.NewTracker(api)
	// The Service name's first certificate took 35 s to 4 min (ACME dns-01)
	// in the runs so far; allow well beyond that.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	b := make([]byte, 3)
	rand.Read(b)
	run := hex.EncodeToString(b)

	grant := policy.Snippet{Grants: []map[string]any{
		{"src": []string{"tag:ttest"}, "dst": []string{svcName}, "ip": []string{"tcp:443"}},
	}}
	ar, err := policy.ApplyRetry(ctx, api, grant, policy.Options{AllowTags: []string{"tag:ttest"}, AllowSrcs: []string{"tag:ttest"}})
	if err != nil {
		t.Fatalf("policy: %v", err)
	}
	if ar.Changed {
		p := filepath.Join(filepath.Dir(keyFile), strings.TrimSuffix(filepath.Base(keyFile), "_api.env")+"_acl.pre-749-svc-https-"+run+".hujson")
		if err := os.WriteFile(p, ar.Before, 0o600); err != nil {
			t.Logf("policy backup %s: %v", p, err)
		}
		t.Logf("policy: added %s (If-Match %s; previous copy %s)", ar.Added.HuJSON(), ar.OldETag, p)
	}

	if _, err := api.PutService(ctx, tsapi.Service{Name: svcName, Comment: "tw tssvc https e2e " + run, Ports: []string{"tcp:80", "tcp:443"}}); err != nil {
		t.Fatalf("put service: %v", err)
	}
	t.Cleanup(func() {
		cctx, cc := context.WithTimeout(context.Background(), time.Minute)
		defer cc()
		if err := api.DeleteService(cctx, svcName); err != nil {
			t.Errorf("delete service: %v", err)
		}
		rep := tracker.Cleanup(cctx, "ttest-tssvc-"+run)
		t.Logf("cleanup: %+v", rep)
	})

	node := func(name string) *tsnet.Server {
		k, err := api.CreateKey(ctx, tsapi.KeyOptions{Tags: []string{"tag:ttest"}, Ephemeral: true, Preauthorized: true, ExpirySeconds: 600, Description: "tw tssvc https e2e"})
		if err != nil {
			t.Fatalf("mint: %v", err)
		}
		t.Cleanup(func() { api.DeleteKey(context.Background(), k.ID) })
		// One cached Let's Encrypt account, and the Service's certificate, for
		// every run (#790): a new account per node exhausts the 10
		// registrations per IP per 3 hours, a new certificate per run the 5
		// per name per week.
		dir := t.TempDir()
		if err := acmecache.LinkFrom(acmecache.TestCache(), dir); err != nil {
			t.Logf("shared ACME certs dir (the node uses its own): %v", err)
		}
		s := &tsnet.Server{Hostname: name, Dir: dir, AuthKey: k.Secret, Ephemeral: true,
			ControlURL: "https://controlplane.tailscale.com", Logf: func(f string, a ...any) {
				// Certificate issuance is the slow, flaky part: keep its lines.
				if l := fmt.Sprintf(f, a...); strings.Contains(strings.ToLower(l), "acme") || strings.Contains(l, "cert") {
					t.Logf("%s: %s", name, l)
				}
			}}
		st, err := s.Up(ctx)
		if err != nil {
			t.Fatalf("up %s: %v", name, err)
		}
		tracker.Track(string(st.Self.ID), name)
		t.Cleanup(func() { s.Close() })
		return s
	}
	host := node("ttest-tssvc-" + run + "-a")
	client := node("ttest-tssvc-" + run + "-b")
	hlc, _ := host.LocalClient()
	hlc.OmitAuth = true
	clc, _ := client.LocalClient()
	cst, _ := clc.StatusWithoutPeers(ctx)
	fqdn := tssvc.Label(svcName) + "." + tailnet

	// The backend: TLS terminated here, in process, with the certificate
	// the host's LocalAPI returns for the Service name.
	h := tssvc.NewHost(host, hlc)
	cl := tssvc.NewConnListener(tssvc.Addr{Name: svcName})
	tlsLn := tls.NewListener(cl, &tls.Config{GetCertificate: hlc.GetCertificate, NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12})
	h.Route(443, cl.Deliver)
	go http.Serve(tlsLn, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wi, err := tssvc.WhoIs(r.Context(), hlc, r.RemoteAddr)
		if err != nil {
			http.Error(w, "whois: "+err.Error(), 500)
			return
		}
		fmt.Fprintf(w, "%s %s %v", wi.Node.StableID, r.RemoteAddr, r.TLS != nil)
	}))

	st := time.Now()
	if err := h.Advertise(ctx, svcName, 80, 443); err != nil {
		t.Fatalf("advertise: %v", err)
	}
	defer h.Close(context.Background())

	// Step 0a: does control give the host the Service name as a cert domain?
	var certDomains []string
	for {
		s, err := hlc.StatusWithoutPeers(ctx)
		if err == nil {
			certDomains = s.CertDomains
			if slices.Contains(certDomains, fqdn) {
				break
			}
		}
		if time.Since(st) > 3*time.Minute {
			t.Fatalf("host's CertDomains never listed %s (have %v)", fqdn, certDomains)
		}
		time.Sleep(time.Second)
	}
	t.Logf("CertDomains lists the Service name %v after advertise: %v", time.Since(st).Round(time.Second), certDomains)

	// Step 0b: the certificate itself, from the host's LocalAPI.
	cst0 := time.Now()
	certPEM, _, err := hlc.CertPair(ctx, fqdn)
	if err != nil {
		t.Fatalf("CertPair(%s): %v", fqdn, err)
	}
	t.Logf("CertPair(%s) took %v (%d bytes)", fqdn, time.Since(cst0).Round(time.Second), len(certPEM))

	// Step 0c: a TLS call to the VIP on :443 from another node, verified
	// against the public roots, reaches our handler with the real caller.
	hc := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DialContext: client.Dial, DisableKeepAlives: true}}
	var body string
	var lastErr error
	for t0 := time.Now(); time.Since(t0) < 3*time.Minute; time.Sleep(time.Second) {
		resp, err := hc.Get("https://" + fqdn + "/")
		if err != nil {
			lastErr = err
			continue
		}
		bb, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			lastErr = fmt.Errorf("%d %s", resp.StatusCode, bb)
			continue
		}
		body, lastErr = string(bb), nil
		break
	}
	if lastErr != nil {
		t.Fatalf("https via service: %v", lastErr)
	}
	f := strings.Fields(body)
	if len(f) != 3 || f[2] != "true" {
		t.Fatalf("unexpected response %q", body)
	}
	if f[0] != string(cst.Self.ID) {
		t.Fatalf("WhoIs identity = %s, want the client's node %s", f[0], cst.Self.ID)
	}
	t.Logf("https://%s/ answered %v after advertise; caller identity preserved: %s (src %s)", fqdn, time.Since(st).Round(time.Second), f[0], f[1])
}
