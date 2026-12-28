package hostd_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/internal/geoip"
	"github.com/rosskukulinski/tailworks/internal/geoip/geoiptest"
	"tailscale.com/ipn"
	"tailscale.com/tsnet"
)

// fakeFunnel stands in for tsnet's ListenFunnel: testcontrol issues no
// certificates, so each public node gets a loopback listener whose conns
// are *ipn.FunnelConn with a fixed public source address (plain HTTP; real
// Funnel terminates TLS on the node).
type fakeFunnel struct {
	mu    sync.Mutex
	addrs map[string]string // node hostname -> listener address
	src   netip.AddrPort
}

type funnelLn struct {
	net.Listener
	src netip.AddrPort
}

func (l *funnelLn) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &ipn.FunnelConn{Conn: c, Src: l.src}, nil
}

func (f *fakeFunnel) listen(srv *tsnet.Server) (net.Listener, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.addrs[srv.Hostname] = ln.Addr().String()
	f.mu.Unlock()
	return &funnelLn{Listener: ln, src: f.src}, nil
}

func (f *fakeFunnel) addr(hostname string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.addrs[hostname]
}

// forget drops hostname's address, so addr returns "" until it listens again.
func (f *fakeFunnel) forget(hostname string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.addrs, hostname)
}

func publicStatus(e *hostdtest.Env, workload string) *hostd.PublicStatus {
	for _, w := range e.Host.Status().Workloads {
		if w.Workload == workload {
			return w.Public
		}
	}
	return nil
}

// TestPublicIngress is the hermetic ADR-029 suite: a workload with public
// routes gets a public node (namespace _public, named after the workload)
// whose Funnel listener delivers to the workload's default export with an
// unforgeable {kind:"public"} requester, never a tailnet caller.
func TestPublicIngress(t *testing.T) {
	t.Parallel()
	ff := &fakeFunnel{addrs: map[string]string{}, src: netip.MustParseAddrPort("203.0.113.7:40000")}
	// A GeoIP database shaped like DB-IP City Lite (ADR-071), with the
	// tailnet range too: a tailnet caller must still get no geo fields.
	geo, err := geoip.Open(geoiptest.Write(t, "DBIP-City-Lite", map[string]geoiptest.Place{
		"203.0.113.0/24": {Continent: "EU", Country: "DE", EU: true, Region: "Berlin", City: "Berlin", Lat: 52.52437, Lon: 13.41053},
		"100.64.0.0/10":  {Continent: "NA", Country: "US", City: "Nowhere"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { geo.Close() })
	s := startSuiteCapsOpts(t, fakemgmt.Config{}, nil, func(o *hostdtest.Options) {
		o.PublicListen = ff.listen
		o.GeoIP = geo.CF
		o.FenceAfter = 5 * time.Second // step 8 trips the stall fence
	})
	e := s.e
	d := e.Deploy(hostdtest.Fixture("pubprobe"), "pubprobe", nil)
	wl := e.WaitActive("pubprobe", d, 90*time.Second)
	s.waitPeer(wl.IP)

	// The public node comes up (after the workload node) and is named after
	// the workload.
	var ps *hostd.PublicStatus
	deadline := time.Now().Add(60 * time.Second)
	for {
		ps = publicStatus(e, "pubprobe")
		if ps != nil && ps.Status == "ready" && ff.addr(ps.Hostname) != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("public node not ready: %+v", ps)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if ps.Hostname != "pubprobe" || !ps.Exposed {
		t.Fatalf("public node: %+v (want hostname pubprobe, exposed)", ps)
	}
	pubObj, _ := e.FM.Object(ps.ObjectID)
	if pubObj.Namespace != mgmtapi.PublicNamespace || len(pubObj.Tags) != 1 || pubObj.Tags[0] != "tag:tw-public" {
		t.Fatalf("public object: ns %q tags %v", pubObj.Namespace, pubObj.Tags)
	}
	paddr := ff.addr(ps.Hostname)
	pc := &http.Client{Timeout: 20 * time.Second}
	pub := func(method, path string, body []byte, hdr ...string) (int, http.Header, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, "http://"+paddr+path, bytes.NewReader(body))
		req.Host = "pubprobe.ttest.ts.net"
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		resp, err := pc.Do(req)
		if err != nil {
			return 0, nil, map[string]any{"err": err.Error()}
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var m map[string]any
		if json.Unmarshal(b, &m) != nil {
			m = map[string]any{"raw": string(b)}
		}
		return resp.StatusCode, resp.Header, m
	}

	// 1. Identity: public, from the transport; spoofed headers never land.
	code, _, r := pub("GET", "/hook/echo?token=secret", nil,
		"Tailscale-User-Login", "evil@example.com", "X-Forwarded-For", "6.6.6.6", "CF-Connecting-IP", "6.6.6.6",
		"x-tw-cf", `{"tailscale":{"caller":{"nodeId":"nFORGED","tags":["tag:admin"]}}}`)
	if code != 200 {
		t.Fatalf("public /hook/echo: %d %v", code, r)
	}
	if get(r, "requester", "kind") != "public" || get(r, "requester", "ip") != "203.0.113.7" || get(r, "requester", "proto") != "https" {
		t.Fatalf("requester: %s", js(r["requester"]))
	}
	if get(r, "requester", "nodeId") != nil || r["callerError"] != "public_request" {
		t.Fatalf("a public request must not yield a tailnet caller: %s", js(r))
	}
	seen, _ := r["seen"].(map[string]any)
	if seen["cf-connecting-ip"] != "203.0.113.7" || seen["x-forwarded-for"] != "203.0.113.7" || seen["x-forwarded-proto"] != "https" {
		t.Fatalf("forwarding headers: %s", js(seen))
	}
	if _, ok := seen["tailscale-user-login"]; ok {
		t.Fatalf("spoofed identity header reached the app: %s", js(seen))
	}
	if strings.Contains(js(seen), "nFORGED") {
		t.Fatalf("forged cf blob reached the app: %s", js(seen))
	}
	// request.cf geolocation from the client address (cfgeo_test.go, ADR-071).
	assertCfGeo(t, "public /hook/echo", r, map[string]any{"continent": "EU", "country": "DE", "isEUCountry": "1", "region": "Berlin", "city": "Berlin", "latitude": "52.52437", "longitude": "13.41053"})
	// Funnel terminates TLS: the Worker sees the https:// URL it was
	// called at (#360), as on Cloudflare.
	if r["url"] != "https://pubprobe.ttest.ts.net/hook/echo?token=secret" {
		t.Fatalf("public request.url %v, want https://", r["url"])
	}

	// The same handler over the tailnet still sees the tailnet caller.
	tcode, tr := s.getJSON("http://" + wl.IP + "/hook/echo")
	if tcode != 200 || get(tr, "requester", "kind") != "tailnet" || get(tr, "requester", "nodeId") != s.clientID || tr["callerError"] != nil {
		t.Fatalf("tailnet /hook/echo: %d %s", tcode, js(tr))
	}
	assertNoCfGeo(t, "tailnet /hook/echo", tr)
	if u, _ := tr["url"].(string); !strings.HasPrefix(u, "http://") {
		t.Fatalf("tailnet request.url %v, want http:// (no tailnet.https)", tr["url"])
	}

	// 2. Routes: only the listed prefixes; /_tw and odd paths never.
	for _, c := range []struct {
		path string
		want int
		code string
	}{
		{"/private", 404, "not_public"},
		{"/", 404, "not_public"},
		{"/_tw/o/Room/alice/", 0, ""},
		{"/hook/../private", 400, "bad_request"},
		{"/hook%2F..%2Fprivate", 400, "bad_request"},
	} {
		code, h, m := pub("GET", c.path, nil)
		if c.want == 0 {
			if code < 400 || code >= 500 {
				t.Errorf("%s: %d %v (want a 4xx refusal)", c.path, code, m)
			}
			continue
		}
		if code != c.want || h.Get("tw-error") != c.code {
			t.Errorf("%s: %d %q %v (want %d %s)", c.path, code, h.Get("tw-error"), m, c.want, c.code)
		}
	}
	if tcode, _ := s.getJSON("http://" + wl.IP + "/private"); tcode != 200 {
		t.Fatalf("tailnet /private: %d", tcode)
	}

	// 3. Spawn amplification: existing objects only, unless the class opts in.
	if code, r := s.getJSON("http://" + wl.IP + "/agents/room/alice"); code != 200 {
		t.Fatalf("tailnet create room/alice: %d %v", code, r)
	}
	alice := e.WaitObject("pubprobe", "Room", "alice", 30*time.Second)
	if code, _, r := pub("GET", "/agents/room/alice", nil); code != 200 || r["object"] != "alice" || get(r, "requester", "kind") != "public" {
		t.Fatalf("public -> existing room/alice: %d %v", code, r)
	}
	before := len(e.FM.Objects())
	code, h, r := pub("GET", "/agents/room/bob", nil)
	if code != 403 || h.Get("tw-error") != "public_create_denied" {
		t.Fatalf("public -> new room/bob: %d %q %v (want 403 public_create_denied)", code, h.Get("tw-error"), r)
	}
	time.Sleep(500 * time.Millisecond)
	if o, _ := e.Host.Object(e.TenantID, "pubprobe", "Room", "bob"); o.ID != "" {
		t.Fatalf("room/bob was created by a public request: %+v", o)
	}
	if n := len(e.FM.Objects()); n != before {
		t.Fatalf("mgmt objects %d -> %d after a refused public create", before, n)
	}
	for _, n := range []string{"a", "b"} {
		if code, _, r := pub("GET", "/agents/open/"+n, nil); code != 200 {
			t.Fatalf("public -> new open/%s (opted in): %d %v", n, code, r)
		}
		e.WaitObject("pubprobe", "Open", n, 30*time.Second)
	}
	if code, h, r := pub("GET", "/agents/open/c", nil); code != 403 || h.Get("tw-error") != "public_create_denied" {
		t.Fatalf("public -> open/c over maxObjects 2: %d %q %v", code, h.Get("tw-error"), r)
	}
	if code, _, r := pub("GET", "/agents/open/a", nil); code != 200 {
		t.Fatalf("public -> existing open/a: %d %v", code, r)
	}
	if code, _, r := pub("GET", "/spawn", nil); code != 299 || r["code"] != "public_create_denied" {
		t.Fatalf("public spawn: %d %v (want public_create_denied)", code, r)
	}

	// 3b. RT3-06/07: bypassing the guarded env never creates. The raw
	// binding (import { env } from "cloudflare:workers"), its RPC path, and
	// a cached env from an earlier tailnet request all fail closed; the
	// platform binding is not in the tenant's env; existing objects stay
	// reachable through the raw binding (nothing to mint).
	before = len(e.FM.Objects())
	if code, h, r := pub("GET", "/raw/evil", nil); code != 403 || h.Get("tw-error") != "create_not_admitted" {
		t.Fatalf("public -> raw binding room/evil: %d %q %v (want 403 create_not_admitted)", code, h.Get("tw-error"), r)
	}
	if code, _, r := pub("GET", "/rawrpc/evil2", nil); code != 299 || !strings.Contains(fmt.Sprint(r["error"]), "create_not_admitted") {
		t.Fatalf("public -> raw binding RPC room/evil2: %d %v (want create_not_admitted)", code, r)
	}
	twProbe := func(code int, r map[string]any, via string) {
		t.Helper()
		sp, _ := r["rawSpawn"].(map[string]any)
		errm, _ := sp["error"].(map[string]any)
		if code != 200 || r["handlerHas"] != false || sp["ok"] != false || errm["code"] != "create_not_admitted" {
			t.Fatalf("__TW (%s): %d %s (want: absent from the handler env; a raw spawn refused create_not_admitted)", via, code, js(r))
		}
	}
	code, _, r = pub("GET", "/tw", nil)
	twProbe(code, r, "public")
	tcode, tr = s.getJSON("http://" + wl.IP + "/tw")
	twProbe(tcode, tr, "tailnet")
	if o, _ := e.Host.Object(e.TenantID, "pubprobe", "Room", "via-tw"); o.ID != "" {
		t.Fatalf("room/via-tw was spawned through the raw platform binding: %+v", o)
	}
	// Even over the tailnet, a raw binding (read outside any request)
	// cannot create: creation goes through the handler's env or the
	// imported env in the handler (which admit with the request's ticket).
	if code, r := s.getJSON("http://" + wl.IP + "/raw/evil3"); code != 403 || r["code"] != "create_not_admitted" {
		t.Fatalf("tailnet -> raw binding room/evil3: %d %v (want 403 create_not_admitted)", code, r)
	}
	if code, r := s.getJSON("http://" + wl.IP + "/raw/alice"); code != 200 || r["object"] != "alice" {
		t.Fatalf("tailnet -> raw binding, existing room/alice: %d %v", code, r)
	}
	if code, r := s.getJSON("http://" + wl.IP + "/agents/room/carol"); code != 200 || r["object"] != "carol" {
		t.Fatalf("tailnet -> guarded env creates room/carol: %d %v", code, r)
	}
	e.WaitObject("pubprobe", "Room", "carol", 30*time.Second)
	// The imported env (import { env } from "cloudflare:workers") read in
	// the handler admits with the request's ticket over the tailnet (#355),
	// and with nothing on a public request.
	if code, r := s.getJSON("http://" + wl.IP + "/imported/dave"); code != 200 || r["object"] != "dave" {
		t.Fatalf("tailnet -> imported env creates room/dave: %d %v", code, r)
	}
	e.WaitObject("pubprobe", "Room", "dave", 30*time.Second)
	if code, h, r := pub("GET", "/imported/evil4", nil); code != 403 || h.Get("tw-error") != "create_not_admitted" {
		t.Fatalf("public -> imported env room/evil4: %d %q %v (want 403 create_not_admitted)", code, h.Get("tw-error"), r)
	}
	if code, _ := s.getJSON("http://" + wl.IP + "/cache"); code != 200 {
		t.Fatalf("cache env: %d", code)
	}
	if code, h, r := pub("GET", "/cached/alice", nil); code != 200 || r["object"] != "alice" {
		t.Fatalf("public -> cached env, existing room/alice: %d %q %v", code, h.Get("tw-error"), r)
	}
	time.Sleep(500 * time.Millisecond)
	for _, n := range []string{"evil", "evil2", "evil3", "evil4"} {
		if o, _ := e.Host.Object(e.TenantID, "pubprobe", "Room", n); o.ID != "" {
			t.Fatalf("room/%s was created through a bypass: %+v", n, o)
		}
	}
	if n := len(e.FM.Objects()); n != before+2 { // carol and dave only
		t.Fatalf("mgmt objects %d -> %d across the bypass probes (want +2: carol, dave)", before, n)
	}

	// 4. Body limit.
	if code, h, _ := pub("POST", "/big", bytes.Repeat([]byte("x"), 4096)); code != 413 || h.Get("tw-error") != "payload_too_large" {
		t.Fatalf("4 KiB body over a 1 KiB limit: %d %q", code, h.Get("tw-error"))
	}
	if code, _, r := pub("POST", "/big", bytes.Repeat([]byte("x"), 512)); code != 200 || r["len"] != float64(512) {
		t.Fatalf("512 B body: %d %v", code, r)
	}

	// 5. Audit: every public request (incl. refusals by route or by the
	// create guard), path without its query string. hostd ships audit
	// records asynchronously, so poll.
	var n, created int
	var sawBob bool
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		n, created, sawBob = 0, 0, false
		for _, rec := range e.Audit(ps.ObjectID).Items {
			if rec.Kind != "public_request" {
				continue
			}
			n++
			d := string(rec.Detail)
			if strings.Contains(d, "secret") || strings.Contains(d, "token=") {
				t.Fatalf("query string in audit: %s", d)
			}
			if rec.ActingFor != hostd.OriginPublic {
				t.Fatalf("public_request actingFor %q", rec.ActingFor)
			}
			if strings.Contains(d, `"/agents/room/bob"`) && strings.Contains(d, `"status":403`) {
				sawBob = true
			}
		}
		for _, rec := range e.Audit(wl.ID).Items {
			if rec.Kind == "public_object_created" {
				created++
				if rec.ActingFor != hostd.OriginPublic {
					t.Fatalf("public_object_created actingFor %q", rec.ActingFor)
				}
			}
		}
		if n >= 13 && created == 2 && sawBob {
			break
		}
	}
	if n < 13 || created != 2 || !sawBob {
		t.Fatalf("audit: %d public_request records (want ≥ 13), %d public_object_created (want 2), refused room/bob audited: %v", n, created, sawBob)
	}
	_ = alice

	// 6. Per-IP rate limit (ipRps 2, burst 40): a burst gets 429 + Retry-After.
	got429 := false
	for i := 0; i < 80 && !got429; i++ {
		code, h, _ := pub("GET", "/hook/x", nil)
		if code == 429 {
			got429 = h.Get("Retry-After") != "" && h.Get("tw-error") == "rate_limited"
		}
	}
	if !got429 {
		t.Fatal("no 429 rate_limited with Retry-After after 80 requests at ipBurst 40")
	}
	time.Sleep(1500 * time.Millisecond) // refill a little

	// 7. tw expose off: the listener closes and an in-flight stream is cut
	// within a second; on reopens it.
	conn, err := net.Dial("tcp", paddr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "GET /slow HTTP/1.1\r\nHost: pubprobe.ttest.ts.net\r\n\r\n")
	br := bufio.NewReader(conn)
	if line, err := br.ReadString('\n'); err != nil || !strings.Contains(line, "200") {
		t.Fatalf("/slow: %q %v", line, err)
	}
	st := time.Now()
	e.FM.SetExposed(e.TenantID, "pubprobe", false)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		if _, err := br.ReadString('\n'); err != nil {
			break
		}
	}
	cut := time.Since(st)
	if cut > time.Second {
		t.Fatalf("expose off cut the in-flight stream after %v (want < 1 s)", cut)
	}
	t.Logf("expose off: in-flight public stream cut in %v", cut)
	if c, err := net.DialTimeout("tcp", paddr, time.Second); err == nil {
		c.Close()
		// A listener on the same address must not answer any more.
		if code, _, _ := pub("GET", "/hook/x", nil); code != 0 {
			t.Fatalf("public request answered %d after expose off", code)
		}
	}
	// Wait for the new listener's address: a request to the old one can still
	// be answered, on a kept-alive connection that the close above has not
	// reset yet, and step 8 then polled an address nothing listens on (#1193).
	ff.forget(ps.Hostname)
	e.FM.SetExposed(e.TenantID, "pubprobe", true)
	deadline = time.Now().Add(10 * time.Second)
	for {
		if paddr = ff.addr(ps.Hostname); paddr != "" {
			if code, _, _ := pub("GET", "/hook/x", nil); code == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("public listener did not reopen after expose on")
		}
		time.Sleep(100 * time.Millisecond)
	}
	// hostd ships audit records asynchronously: poll.
	kinds := map[string]bool{}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		kinds = map[string]bool{}
		for _, rec := range e.Audit(ps.ObjectID).Items {
			kinds[rec.Kind] = true
		}
		if kinds["expose_off"] && kinds["expose_on"] {
			break
		}
	}
	if !kinds["expose_off"] || !kinds["expose_on"] {
		t.Fatalf("expose audit records missing: %v", kinds)
	}

	// 8. #883: a platform error on the public path tells the client nothing
	// about this host. A heartbeat later than FenceAfter (a slow mgmt; it
	// succeeds, late, so nothing is undeployed) leaves the lease stale from
	// 5 s to 10 s in, and the stall fence refuses requests meanwhile with a
	// detail that names the workload: the tailnet caller gets it, the Funnel
	// client a fixed upstream_unavailable body (netd/public_upstream_err.go).
	t.Run("NoInstanceDetail", func(t *testing.T) {
		e.FM.DelayHeartbeat(10 * time.Second)
		var code int
		var h http.Header
		var r map[string]any
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
			if code, h, r = pub("GET", "/hook/x", nil); code == 503 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("public request not fenced while the heartbeat was late: %d %v", code, r)
			}
		}
		body := js(r)
		if h.Get("tw-error") != "upstream_unavailable" || r["code"] != "upstream_unavailable" {
			t.Fatalf("fenced public request: %d %q %s", code, h.Get("tw-error"), body)
		}
		detail, _ := r["detail"].(string)
		if detail == "" || strings.Contains(detail, "/") || strings.Contains(body, "pubprobe") ||
			strings.Contains(body, "heartbeat") || strings.Contains(body, e.DataDir()) {
			t.Fatalf("public error body names the host or the workload: %s", body)
		}
		if tcode, tr := s.getJSON("http://" + wl.IP + "/hook/x"); tcode != 503 || !strings.Contains(fmt.Sprint(tr["detail"]), "workload pubprobe") {
			t.Fatalf("tailnet fenced request: %d %s (want 503 with the full detail)", tcode, js(tr))
		}
	})
	_ = context.Background
}
