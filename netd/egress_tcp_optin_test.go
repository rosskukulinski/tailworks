package netd_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/netd"
)

// recHandler keeps slog records (the registry's log) for assertions.
type recHandler struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (h *recHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *recHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	h.recs = append(h.recs, r)
	h.mu.Unlock()
	return nil
}
func (h *recHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recHandler) WithGroup(string) slog.Handler      { return h }

// count is how many records have msg and attr key=value.
func (h *recHandler) count(msg, key, value string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, r := range h.recs {
		if r.Message != msg {
			continue
		}
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == key && a.Value.String() == value {
				n++
				return false
			}
			return true
		})
	}
	return n
}

// TestInternetEgressTCPOptIn (issue #914; ADR-049/ADR-052 amendment of
// 2026-12-13), through netd's real dial path with a hermetic internet:
// a raw TCP socket to an internet destination (DialEgressTCP: connect(),
// node:net, a Node app's CONNECT) is refused unless the object's policy
// has TCP, while fetch() and the HTTP CONNECT path (DialEgress) are not
// affected; the opt-in keeps the port policy and the SSRF guard; the list
// form limits sockets to its entries; and the per-workload flow cap
// refuses the flow over the burst with internet_flow_limit, before DNS,
// logs once per episode and reports the episode once with its count.
func TestInternetEgressTCPOptIn(t *testing.T) {
	inet := newFakeInternet(t)
	inet.answer("api.example.com", "203.0.113.10")
	inet.answer("also.example.com", "203.0.113.11")
	inet.answer("smtp.example.com", "203.0.113.20")
	policies := map[string]netd.InternetPolicy{
		"a": {},                                                                             // tailnet.egress.tcp absent
		"e": {TCP: true},                                                                    // tailnet.egress.tcp: true
		"f": {TCP: true, TCPAllow: []string{"api.example.com:80"}},                          // tailnet.egress.tcp: ["api.example.com:80"]
		"g": {TCP: true, FlowKey: "wl-g", FlowRate: 0.001, FlowBurst: 2},                    // a cap that never refills in the test
		"h": {TCP: true, FlowKey: "wl-h", FlowRate: 1, FlowBurst: 2},                        // full again after 2 s
		"i": {Allow: []string{"api.example.com"}, TCP: true, FlowKey: "wl-i", FlowRate: -1}, // the host's cap, turned off for this policy
	}
	logs := &recHandler{}
	var capMu sync.Mutex
	var episodes []netd.InternetFlowCap
	e := startEnvWith(t, func(c *netd.Config) {
		c.Logger = slog.New(logs)
		c.Internet = inet.config(func(id string) netd.InternetPolicy { return policies[id] })
		// The host's cap (tw-hostd -internet-flow-rate): 4 flows, then none
		// for the rest of the test. Objects a, e and f open at most two.
		c.Internet.FlowRate, c.Internet.FlowBurst = 0.001, 4
		c.Internet.OnFlowCap = func(ev netd.InternetFlowCap) {
			capMu.Lock()
			episodes = append(episodes, ev)
			capMu.Unlock()
		}
	}, "a", "e", "f", "g", "h", "i")
	ctx := context.Background()

	fetch := func(t *testing.T, obj, u string) (int, string, netd.Error) {
		t.Helper()
		code, h, b := e.get("http://"+e.objIP[obj]+"/egress?url="+url.QueryEscape(u), nil)
		var er netd.Error
		json.Unmarshal(b, &er)
		return code, h.Get(netd.HeaderError), er
	}
	// httpOver sends one GET over a raw socket and returns the status.
	httpOver := func(t *testing.T, obj, dst string) int {
		t.Helper()
		c, err := e.reg.DialEgressTCP(ctx, obj, dst)
		if err != nil {
			t.Fatalf("socket %s → %s: %v", obj, dst, err)
		}
		defer c.Close()
		host, _, _ := strings.Cut(dst, ":")
		fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", host)
		resp, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatalf("socket %s → %s: reading the response: %v", obj, dst, err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	refused := func(t *testing.T, obj, dst, code string) netd.Error {
		t.Helper()
		_, err := e.reg.DialEgressTCP(ctx, obj, dst)
		ne, ok := netd.AsError(err)
		if !ok || ne.Code != code || ne.Object != obj || ne.Destination != dst {
			t.Fatalf("socket %s → %s: %v, want %s for %s", obj, dst, err, code, dst)
		}
		if ne.Status() == http.StatusBadGateway {
			t.Errorf("%s has no HTTP status of its own (Status() falls back to 502)", code)
		}
		return *ne
	}
	assertNoBadDial := func(t *testing.T) {
		t.Helper()
		if _, _, bad, _ := inet.snapshot(); len(bad) > 0 {
			t.Fatalf("the guard let these addresses reach Dial: %v", bad)
		}
	}

	t.Run("SocketOffByDefault", func(t *testing.T) {
		rBefore, before, _, _ := inet.snapshot()
		for _, dst := range []string{"api.example.com:80", "203.0.113.10:8080", "api.example.com:5432"} {
			ne := refused(t, "a", dst, netd.CodeTCPEgressUnavailable)
			if !strings.Contains(ne.Detail, "tailnet.egress.tcp") || !strings.Contains(ne.Detail, "fetch() is not affected") || !strings.Contains(ne.Detail, netd.RecipeInternetAPI) {
				t.Errorf("%s: detail %q should name the setting, say fetch() is unaffected and link the recipe", dst, ne.Detail)
			}
		}
		if resolved, after, _, _ := inet.snapshot(); len(after) != len(before) || len(resolved) != len(rBefore) {
			t.Fatalf("a refused socket dialled or resolved: dialled %v resolved %v", after[len(before):], resolved[len(rBefore):])
		}
		// fetch() to the same destinations is on by default, as before.
		if code, te, er := fetch(t, "a", "http://api.example.com/hi"); code != 200 || te != "" {
			t.Fatalf("fetch(api.example.com) with tcp off: %d %q %+v", code, te, er)
		}
		// So is the HTTP CONNECT path (a Node app's fetch() through its proxy).
		c, err := e.reg.DialEgress(ctx, "a", "api.example.com:80")
		if err != nil {
			t.Fatalf("DialEgress (HTTP CONNECT) with tcp off: %v", err)
		}
		c.Close()
		// A socket to a tailnet peer never needed the opt-in.
		c, err = e.reg.DialEgressTCP(ctx, "a", e.echo.IP4+":80")
		if err != nil {
			t.Fatalf("socket to a tailnet peer with tcp off: %v", err)
		}
		c.Close()
		assertNoBadDial(t)
	})

	t.Run("SocketOptIn", func(t *testing.T) {
		if st := httpOver(t, "e", "api.example.com:80"); st != 200 {
			t.Fatalf("socket with tcp: true: HTTP %d", st)
		}
		if _, dialled, _, _ := inet.snapshot(); !contains(dialled, "203.0.113.10:80") {
			t.Fatalf("dialled %v, want the checked address 203.0.113.10:80", dialled)
		}
		// The opt-in opens sockets, not port 25 and not the guard.
		refused(t, "e", "smtp.example.com:25", netd.CodeInternetPortRefused)
		refused(t, "e", "169.254.169.254:80", netd.CodeForbiddenDestination)
		assertNoBadDial(t)
	})

	t.Run("SocketList", func(t *testing.T) {
		if st := httpOver(t, "f", "api.example.com:80"); st != 200 {
			t.Fatalf("socket to a listed destination: HTTP %d", st)
		}
		ne := refused(t, "f", "also.example.com:80", netd.CodeTCPEgressUnavailable)
		if !strings.Contains(ne.Detail, "tailnet.egress.tcp list") {
			t.Errorf("detail %q should name the list", ne.Detail)
		}
		// An entry that names a port covers that port only.
		refused(t, "f", "api.example.com:8080", netd.CodeTCPEgressUnavailable)
		if resolved, _, _, _ := inet.snapshot(); contains(resolved, "also.example.com") {
			t.Error("a destination off the tcp list was looked up on the host")
		}
		// fetch() is not limited by the tcp list.
		if code, te, _ := fetch(t, "f", "http://also.example.com/"); code != 200 || te != "" {
			t.Fatalf("fetch(also.example.com) with a tcp list: %d %q", code, te)
		}
	})

	t.Run("FlowCap", func(t *testing.T) {
		// Object g's workload may open 2 flows and then (at 0.001/s) none
		// for the rest of the test.
		for i := range 2 {
			if st := httpOver(t, "g", "api.example.com:80"); st != 200 {
				t.Fatalf("flow %d of the burst: HTTP %d", i+1, st)
			}
		}
		rBefore, before, _, _ := inet.snapshot()
		for i := range 3 {
			ne := refused(t, "g", "api.example.com:80", netd.CodeInternetFlowLimit)
			if ne.Status() != http.StatusTooManyRequests || !strings.Contains(ne.Detail, "0.001 new internet flows per second") || !strings.Contains(ne.Detail, "-internet-flow-rate") {
				t.Errorf("refusal %d: status %d detail %q", i+1, ne.Status(), ne.Detail)
			}
		}
		// fetch() over the cap is refused the same way, as a 429.
		if code, te, er := fetch(t, "g", "http://also.example.com/"); code != 429 || te != netd.CodeInternetFlowLimit || er.Object != "g" {
			t.Fatalf("fetch over the cap: %d %q %+v", code, te, er)
		}
		if resolved, after, _, _ := inet.snapshot(); len(after) != len(before) || len(resolved) != len(rBefore) {
			t.Fatalf("a refused flow dialled or resolved: dialled %v resolved %v", after[len(before):], resolved[len(rBefore):])
		}
		// Four refusals, one episode, one log line.
		if n := logs.count("internet flow cap exceeded; refusing new internet flows until the rate drops", "key", "wl-g"); n != 1 {
			t.Fatalf("the episode was logged %d times, want once", n)
		}
		// The episode ends once the bucket is full again, and is reported
		// once with its count: object h refills in 2 s. Its burst and the
		// refusal must come within 1 s (a token at 1/s), which is the bound
		// under test, with a margin for a loaded runner.
		for i := range 2 {
			if st := httpOver(t, "h", "api.example.com:80"); st != 200 {
				t.Fatalf("h: flow %d of the burst: HTTP %d", i+1, st)
			}
		}
		refused(t, "h", "api.example.com:80", netd.CodeInternetFlowLimit)
		time.Sleep(2500 * time.Millisecond)
		if st := httpOver(t, "h", "api.example.com:80"); st != 200 {
			t.Fatalf("h: after the refill: HTTP %d", st)
		}
		capMu.Lock()
		eps := append([]netd.InternetFlowCap(nil), episodes...)
		capMu.Unlock()
		var got *netd.InternetFlowCap
		for i := range eps {
			if eps[i].Key == "wl-h" {
				if got != nil {
					t.Fatalf("episode for wl-h reported twice: %+v", eps)
				}
				got = &eps[i]
			}
		}
		if got == nil || got.Refused != 1 || got.Object != "h" || got.Dst != "api.example.com:80" || got.Rate != 1 || got.Burst != 2 || got.To.Before(got.From) {
			t.Fatalf("episode for wl-h: %+v (all: %+v)", got, eps)
		}
		for _, ev := range eps {
			if ev.Key == "wl-g" {
				t.Fatalf("g's episode can't have ended (its bucket never refills): %+v", ev)
			}
		}
		// A policy can turn the host's cap off: more flows than its burst.
		for i := range 6 {
			if st := httpOver(t, "i", "api.example.com:80"); st != 200 {
				t.Fatalf("i (no cap): flow %d: HTTP %d", i+1, st)
			}
		}
		assertNoBadDial(t)
	})
}
