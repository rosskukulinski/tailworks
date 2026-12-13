package mgmt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
)

// loopbackAllow lets a test deliver to an httptest server on 127.0.0.1,
// the way an operator allows a LAN notifier (tw-mgmt -webhook-allow).
var loopbackAllow = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}

func allowLoopbackWebhooks(c *Config) { c.WebhookAllow = loopbackAllow }

var testEvent = NotificationEvent{Event: "test"}

// TestWebhookDialPolicy (#878): on the host's network a webhook reaches a
// public address only. Loopback, private (RFC 1918, ULA), link-local,
// multicast, unspecified, broadcast, CGNAT, translated forms and this
// machine's own addresses are refused before any connection, all with the
// same message. The allowlist re-enables a network; mgmt's own tailnet
// address stays refused whatever it says.
func TestWebhookDialPolicy(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	sink, srv := newSink(t)
	for _, u := range []string{
		srv.URL + "/hook",
		"http://[::1]:9/",
		"http://10.0.0.5:9/x",
		"http://172.16.0.1:9/",
		"http://192.168.1.50:9/",
		"http://[fc00::1]:9/",
		"http://[fd12:3456::1]:9/",
		"http://169.254.169.254/latest/meta-data/",
		"http://[fe80::1]:9/",
		"http://0.0.0.0:9/",
		"http://224.0.0.1:9/",
		"http://255.255.255.255:9/",
		"http://100.100.100.100/",
		"http://[::ffff:10.0.0.5]:9/",
		"http://[64:ff9b::a00:5]:9/",
		"http://168.63.129.16/",
	} {
		res := e.m.deliver(context.Background(), Webhook{URL: u}, testEvent)
		if res.Delivered || res.Error != webhookRefused || res.Status != 0 {
			t.Errorf("%s: %+v", u, res)
		}
	}
	if sink.count() != 0 {
		t.Fatalf("the loopback sink got %d requests", sink.count())
	}
	// This machine's own address, public or not, and mgmt's own node: its
	// tailnet address and the VIP of a Service it hosts (even reached by a
	// name on the host's network).
	e.m.webhooks.hostAddrs = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("203.0.113.7")} }
	own := []netip.Prefix{netip.MustParsePrefix("100.111.0.1/32"), netip.MustParsePrefix("100.111.0.50/32")}
	e.m.webhooks.tailnetSelf = func(context.Context) ([]netip.Prefix, error) { return own, nil }
	e.m.webhooks.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "mgmt.example.test" {
			return []netip.Addr{netip.MustParseAddr("100.111.0.1")}, nil
		}
		return nil, errors.New("no such host")
	}
	for _, u := range []string{"http://203.0.113.7:9/", "http://mgmt.example.test/v1/tenants"} {
		if res := e.m.deliver(context.Background(), Webhook{URL: u}, testEvent); res.Error != webhookRefused {
			t.Errorf("%s: %+v", u, res)
		}
	}

	// The operator allows the network: the same sink is reached.
	e.m.webhooks.allow = append(append([]netip.Prefix{}, loopbackAllow...), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("203.0.113.0/24"))
	if res := e.m.deliver(context.Background(), Webhook{URL: srv.URL + "/hook"}, testEvent); !res.Delivered || res.Status != 200 || sink.count() != 1 {
		t.Fatalf("allowed: %+v (%d requests)", res, sink.count())
	}
	for _, u := range []string{"http://100.111.0.1/", "http://100.111.0.50/", "http://mgmt.example.test/v1/tenants"} {
		if res := e.m.deliver(context.Background(), Webhook{URL: u}, testEvent); res.Error != webhookRefused || !strings.Contains(res.detail, "mgmt's own tailnet node") {
			t.Errorf("%s with 100.64.0.0/10 allowed: %+v", u, res)
		}
	}
	// So is the Tailscale service address, which this machine's own
	// Tailscale client would answer.
	if res := e.m.deliver(context.Background(), Webhook{URL: "http://100.100.100.100/"}, testEvent); res.Error != webhookRefused || !strings.Contains(res.detail, "Tailscale service address") {
		t.Errorf("100.100.100.100 with 100.64.0.0/10 allowed: %+v", res)
	}
	// The dialer's Control checks the connect address once more (dial only
	// ever hands it checked addresses; this is the second line).
	if err := e.m.webhooks.control("10.0.0.5:80", nil); !errors.Is(err, errWebhookRefused) {
		t.Errorf("control(10.0.0.5): %v", err)
	}
	if err := e.m.webhooks.control("203.0.113.7:80", nil); err != nil {
		t.Errorf("control(allowed 203.0.113.7): %v", err)
	}
	if err := e.m.webhooks.control("100.111.0.1:80", own); !errors.Is(err, errWebhookRefused) {
		t.Errorf("control(mgmt's own 100.111.0.1): %v", err)
	}
}

// TestWebhookHostnamePolicy (#878): a name is resolved first and every
// answer checked; a name with one refused answer is refused whole, before
// any connection (no DNS rebinding past the check), with one message that
// doesn't say what it resolved to. A name the resolver doesn't know is no
// refusal: the tenant gets the resolver's error, as before #878.
func TestWebhookHostnamePolicy(t *testing.T) {
	t.Parallel()
	e := newTestEnvWith(t, allowLoopbackWebhooks)
	sink, srv := newSink(t)
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	e.m.webhooks.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "private.example.test":
			return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
		case "mixed.example.test":
			return []netip.Addr{netip.MustParseAddr("203.0.113.9"), netip.MustParseAddr("10.0.0.5")}, nil
		case "local.example.test":
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		case "empty.example.test":
			return nil, nil
		}
		return nil, errors.New("lookup " + host + ": no such host")
	}
	for _, h := range []string{"private.example.test", "mixed.example.test"} {
		res := e.m.deliver(context.Background(), Webhook{URL: "http://" + h + ":" + port + "/hook"}, testEvent)
		if res.Delivered || res.Error != webhookRefused || !strings.Contains(res.detail, "10.0.0.5") {
			t.Errorf("%s: %+v", h, res)
		}
	}
	for _, h := range []string{"nx.example.test", "empty.example.test"} {
		res := e.m.deliver(context.Background(), Webhook{URL: "http://" + h + ":" + port + "/hook"}, testEvent)
		if res.Delivered || res.Error == webhookRefused || !strings.Contains(res.Error, h) || res.detail != "" {
			t.Errorf("%s: %+v", h, res)
		}
	}
	if sink.count() != 0 {
		t.Fatalf("the sink got %d requests", sink.count())
	}
	// An allowed answer is dialled as the address the check saw.
	res := e.m.deliver(context.Background(), Webhook{URL: "http://local.example.test:" + port + "/hook"}, testEvent)
	if !res.Delivered || sink.count() != 1 {
		t.Fatalf("local.example.test: %+v (%d requests)", res, sink.count())
	}
}

// TestWebhookTailnetPath (#878): a tailnet name (one label, *.ts.net, or
// under the node's MagicDNS suffix, here a Headscale-style "hs.example")
// or address goes through mgmt's own node (Config.TailnetOnlyDial, never
// TailnetDial), after mgmt resolved it with the node's resolver and
// checked every answer: it must be a tailnet address, not mgmt's own node
// (its addresses, a Service VIP it hosts), not the Tailscale service
// address, and not this machine's own Tailscale client unless the operator
// allowed it. A one-label name the tailnet's DNS answers with a LAN
// address is refused (tsnet's dial would send it to the host's network),
// and so is any other name that resolves to a tailnet address (on the
// host's network this machine's Tailscale client would carry it).
func TestWebhookTailnetPath(t *testing.T) {
	t.Parallel()
	sink, srv := newSink(t)
	var mu sync.Mutex
	var dialed []string
	e := newTestEnvWith(t, func(c *Config) {
		c.TailnetDNSSuffix = "HS.Example." // as written, not as the dialer compares it
		c.TailnetSelf = func(context.Context) ([]netip.Prefix, error) {
			return []netip.Prefix{
				netip.MustParsePrefix("100.111.0.1/32"),
				netip.MustParsePrefix("fd7a:115c:a1e0::1/128"),
				netip.MustParsePrefix("100.111.0.50/32"), // the VIP of svc:tw-mgmt, which this replica hosts
			}, nil
		}
		c.TailnetOnlyDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			mu.Lock()
			dialed = append(dialed, addr)
			mu.Unlock()
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		}
		c.TailnetDial = func(context.Context, string, string) (net.Conn, error) {
			t.Error("a webhook used TailnetDial (tsnet.Server.Dial), which can leave through the host's network")
			return nil, errors.New("not for webhooks")
		}
		c.TailnetResolve = func(_ context.Context, host string) ([]netip.Addr, error) {
			switch host {
			case "chat-bot", "chat-bot.t.ts.net", "chat-bot.hs.example":
				return []netip.Addr{netip.MustParseAddr("100.111.0.2")}, nil
			case "tw-mgmt", "tw-mgmt.t.ts.net", "tw-mgmt.hs.example":
				return []netip.Addr{netip.MustParseAddr("100.111.0.50")}, nil
			case "tw-mgmt-1":
				return []netip.Addr{netip.MustParseAddr("100.111.0.1")}, nil
			case "my-laptop": // this machine's own Tailscale client
				return []netip.Addr{netip.MustParseAddr("100.111.0.9")}, nil
			case "printer": // not a tailnet node: the tailnet's DNS forwarded it
				return []netip.Addr{netip.MustParseAddr("192.168.1.50")}, nil
			case "both":
				return []netip.Addr{netip.MustParseAddr("100.111.0.3"), netip.MustParseAddr("10.0.0.3")}, nil
			}
			return nil, errors.New("no such host")
		}
	})
	e.m.webhooks.hostAddrs = func() []netip.Addr {
		return []netip.Addr{netip.MustParseAddr("192.168.1.20"), netip.MustParseAddr("100.111.0.9")}
	}
	// A name outside the tailnet that resolves to a tailnet address: on the
	// host's network this machine's own Tailscale client would carry it.
	e.m.webhooks.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "notifier.corp.example" {
			return []netip.Addr{netip.MustParseAddr("100.111.0.2")}, nil
		}
		return nil, errors.New("no such host")
	}
	refused := []string{
		"http://tw-mgmt/v1/tenants",
		"http://tw-mgmt.t.ts.net/ui",
		"http://tw-mgmt.hs.example/ui",
		"http://tw-mgmt-1/v1/tenants",
		"http://100.111.0.1/",
		"http://100.111.0.50/",
		"http://[fd7a:115c:a1e0::1]:80/",
		"http://100.100.100.100/",
		"http://[fd7a:115c:a1e0::53]/",
		"http://printer/",
		"http://both/",
		"http://notifier.corp.example/hook",
		"http://my-laptop:8080/hook",
		"http://100.111.0.9:8080/hook",
	}
	for _, u := range refused {
		res := e.m.deliver(context.Background(), Webhook{URL: u}, testEvent)
		if res.Delivered || res.Error != webhookRefused {
			t.Errorf("%s: %+v", u, res)
		}
	}
	// A name the tailnet doesn't know is no refusal: the resolver's error.
	if res := e.m.deliver(context.Background(), Webhook{URL: "http://nx/hook"}, testEvent); res.Delivered || res.Error == webhookRefused || !strings.Contains(res.Error, "resolving nx on the tailnet") {
		t.Errorf("nx: %+v", res)
	}
	mu.Lock()
	n := len(dialed)
	mu.Unlock()
	if n != 0 || sink.count() != 0 {
		t.Fatalf("refused targets were dialled: %v (%d requests)", dialed, sink.count())
	}
	deliver := func(u, want string) {
		t.Helper()
		mu.Lock()
		dialed = nil
		mu.Unlock()
		res := e.m.deliver(context.Background(), Webhook{URL: u}, testEvent)
		mu.Lock()
		got := append([]string{}, dialed...)
		mu.Unlock()
		if strings.HasPrefix(u, "https") {
			// The sink speaks plain HTTP: the dial happened, the handshake
			// failed, and the tenant gets the TLS error.
			if res.Delivered || res.Error == "" || res.Error == webhookRefused || len(got) != 1 || got[0] != want {
				t.Errorf("%s: %+v dialed %v", u, res, got)
			}
			return
		}
		if !res.Delivered || len(got) != 1 || got[0] != want {
			t.Errorf("%s: %+v dialed %v, want %s", u, res, got, want)
		}
	}
	for u, want := range map[string]string{
		"http://chat-bot/hook":                 "100.111.0.2:80",
		"http://chat-bot.t.ts.net/hook":        "100.111.0.2:80",
		"http://chat-bot.hs.example/hook":      "100.111.0.2:80",
		"https://chat-bot.t.ts.net:8443/hook":  "100.111.0.2:8443",
		"http://100.111.0.2:8080/hook":         "100.111.0.2:8080",
		"http://[fd7a:115c:a1e0::2]/hook":      "[fd7a:115c:a1e0::2]:80",
		"http://100.111.0.2/hook?token=s3cret": "100.111.0.2:80",
	} {
		deliver(u, want)
	}

	// The operator allows the tailnet range: this machine's own Tailscale
	// client is reached; mgmt's own node and the Tailscale service address
	// still aren't, and a tailnet name still can't lead to the LAN.
	e.m.webhooks.allow = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("fd7a:115c:a1e0::/48"), netip.MustParsePrefix("192.168.0.0/16")}
	deliver("http://my-laptop:8080/hook", "100.111.0.9:8080")
	for _, u := range refused[:len(refused)-2] {
		if res := e.m.deliver(context.Background(), Webhook{URL: u}, testEvent); res.Error != webhookRefused {
			t.Errorf("%s with the tailnet range allowed: %+v", u, res)
		}
	}
}

// TestWebhookTailnetSelfFails (#878): when mgmt can't read its own node's
// addresses, a webhook to a tailnet address is not delivered (with that
// error) rather than delivered unchecked; a webhook to any other address
// doesn't depend on it.
func TestWebhookTailnetSelfFails(t *testing.T) {
	t.Parallel()
	sink, srv := newSink(t)
	var dialed int
	var mu sync.Mutex
	e := newTestEnvWith(t, func(c *Config) {
		allowLoopbackWebhooks(c)
		c.TailnetSelf = func(context.Context) ([]netip.Prefix, error) { return nil, errors.New("localapi: status: EOF") }
		c.TailnetOnlyDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			mu.Lock()
			dialed++
			mu.Unlock()
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		}
		c.TailnetResolve = func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("100.111.0.2")}, nil
		}
	})
	for _, u := range []string{"http://chat-bot/hook", "http://100.111.0.2/hook"} {
		res := e.m.deliver(context.Background(), Webhook{URL: u}, testEvent)
		if res.Delivered || res.Error == webhookRefused || !strings.Contains(res.Error, "own tailnet addresses") {
			t.Errorf("%s: %+v", u, res)
		}
	}
	mu.Lock()
	n := dialed
	mu.Unlock()
	if n != 0 || sink.count() != 0 {
		t.Fatalf("dialled %d times, %d requests", n, sink.count())
	}
	if res := e.m.deliver(context.Background(), Webhook{URL: srv.URL + "/hook"}, testEvent); !res.Delivered || sink.count() != 1 {
		t.Fatalf("the host-network webhook: %+v (%d requests)", res, sink.count())
	}
}

// TestWebhookRedirectNotFollowed (#878): a redirect is reported as the
// webhook's answer, never followed, so it can't lead to an address the
// policy refuses.
func TestWebhookRedirectNotFollowed(t *testing.T) {
	t.Parallel()
	e := newTestEnvWith(t, allowLoopbackWebhooks)
	target, tsrv := newSink(t)
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, tsrv.URL+"/moved", http.StatusFound)
	}))
	t.Cleanup(redirector.Close)
	res := e.m.deliver(context.Background(), Webhook{URL: redirector.URL + "/hook"}, testEvent)
	if res.Delivered || res.Status != 302 || res.Error != "webhook answered 302 Found" || target.count() != 0 {
		t.Fatalf("redirect: %+v (%d requests at the target)", res, target.count())
	}
}

// TestNotifyTestRefusal (#878): POST …/notifications/test answers a
// destination the policy refuses with one message, which never says what
// the name resolved to, and so does the audit record; the address and the
// reason are in mgmt's log, for the operator. A destination the policy
// allows still reports how it failed, as before: the transport's error
// (connection refused on an allowlisted loopback port) or the webhook's
// status line, in the answer and in the audit record.
func TestNotifyTestRefusal(t *testing.T) {
	e := newTestEnvWith(t, allowLoopbackWebhooks)
	tn := v1Tenant(t, e, "t.ts.net", nil)
	path := "/v1/tenants/" + tn + "/notifications"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := ln.Addr().String()
	ln.Close()
	sink, srv := newSink(t)
	sink.mu.Lock()
	sink.status = 503
	sink.mu.Unlock()
	e.m.webhooks.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "internal.example.test" {
			return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
		}
		return nil, errors.New("lookup " + host + ": no such host")
	}
	test := func(u string) string {
		t.Helper()
		e.c.ok("PUT", path, map[string]any{"webhook": map[string]any{"url": u}}, nil)
		var raw map[string]any
		st, _, _ := e.c.doRaw("POST", path+"/test", nil, &raw)
		if st != 200 || raw["delivered"] != false {
			t.Fatalf("%s: %d %v", u, st, raw)
		}
		if body := fmt.Sprint(raw); strings.Contains(body, "s3cret") {
			t.Errorf("%s: the answer leaks the URL's path: %s", u, body)
		}
		got, _ := raw["error"].(string)
		return got
	}

	// Refused: one message, whatever the name resolved to.
	for _, u := range []string{"http://internal.example.test:9/hook/" + hookSecret, "http://10.0.0.5:9/hook/" + hookSecret} {
		if got := test(u); got != webhookRefused {
			t.Errorf("%s: %q", u, got)
		}
	}
	// Allowed: how it failed, as before #878.
	if got := test("http://" + closedPort + "/hook/" + hookSecret); !strings.Contains(got, "connection refused") || got == webhookRefused {
		t.Errorf("an allowed, closed port: %q", got)
	}
	if got := test(srv.URL + "/hook/" + hookSecret); got != "webhook answered 503 Service Unavailable" {
		t.Errorf("an allowed webhook answering 503: %q", got)
	}

	recs, err := e.store.ListAudit(context.Background(), AuditFilter{TenantID: tn, Kinds: []string{"notification_test"}})
	if err != nil || len(recs) != 4 {
		t.Fatalf("audit: %d %v", len(recs), err)
	}
	audited := map[string]string{} // origin -> error
	for _, r := range recs {
		var d struct{ Origin, Error string }
		if err := json.Unmarshal(r.Detail, &d); err != nil {
			t.Fatal(err)
		}
		audited[d.Origin] = d.Error
		if d.Origin == "http://internal.example.test:9" && strings.Contains(string(r.Detail), "10.0.0.5") {
			t.Errorf("the audit record says what the refused name resolved to: %s", r.Detail)
		}
	}
	if audited["http://internal.example.test:9"] != webhookRefused || audited["http://10.0.0.5:9"] != webhookRefused ||
		!strings.Contains(audited["http://"+closedPort], "connection refused") || audited[srv.URL] != "webhook answered 503 Service Unavailable" {
		t.Errorf("audited errors: %q", audited)
	}
	if logs := e.logs.String(); !strings.Contains(logs, "refused by policy: 10.0.0.5 is") {
		t.Errorf("mgmt's log lacks the refusal's address and reason:\n%s", logs)
	}
	assertNoValue(t, e, "s3cret")
}

func TestParseWebhookAllow(t *testing.T) {
	t.Parallel()
	ps, err := ParseWebhookAllow(" 192.168.1.0/24, 10.0.0.7 ,::1 ,fd00::/8, 172.16.5.9/12,")
	if err != nil || FormatWebhookAllow(ps) != "192.168.1.0/24,10.0.0.7/32,::1/128,fd00::/8,172.16.0.0/12" {
		t.Fatalf("parse: %v %v", ps, err)
	}
	if ps, err := ParseWebhookAllow(""); err != nil || ps != nil || FormatWebhookAllow(ps) != "" {
		t.Fatalf("empty: %v %v", ps, err)
	}
	for _, bad := range []string{"x", "192.168.1.0/24,lan", "192.168.1.0/33", "http://10.0.0.0/8"} {
		if _, err := ParseWebhookAllow(bad); err == nil || !strings.Contains(err.Error(), "is not a CIDR") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
