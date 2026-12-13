package netd_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rosskukulinski/tailworks/netd"
)

// syncBuf is a goroutine-safe buffer for a test's host log.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// TestPublicUpstreamErrorIsGeneric (#883): a platform error on the public
// path (a 5xx with a tw-error code: UnixUpstream's dial failure, hostd's
// "no running instance") reaches the Funnel client as a fixed
// upstream_unavailable body that names nothing on the host. The detail
// (the ingress socket under the state directory, which on macOS carries
// the operator's login; the workload name) goes to the host log instead.
// A tenant Worker's own 5xx is the tenant's and passes through unchanged.
func TestPublicUpstreamErrorIsGeneric(t *testing.T) {
	// A state directory shaped like a real one, under a login, with no
	// socket in it: UnixUpstream's dial error names the whole path.
	stateDir := filepath.Join(newRundir(t), "Users", "operator", "state")
	sock := filepath.Join(stateDir, "run", "h", "i7-deadbeef", "ingress.sock")
	const workload = "secret-wl"
	var mu sync.Mutex
	up := netd.UnixUpstream(sock)
	logs := &syncBuf{}
	e := newPubEnv(t, netd.PublicOptions{Routes: []string{"/hook/*"}, Limits: limits(nil), Enabled: true}, func(e *pubEnv) {
		e.logger = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		e.up = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			h := up
			mu.Unlock()
			h.ServeHTTP(w, r)
		})
	})
	setUp := func(h http.Handler) {
		mu.Lock()
		up = h
		mu.Unlock()
	}
	c := e.client(defaultSrc())

	generic := func(name string, resp *http.Response, body string, secrets ...string) {
		t.Helper()
		if resp.StatusCode != 503 || resp.Header.Get("tw-error") != "upstream_unavailable" {
			t.Fatalf("%s: %d %q %s, want 503 upstream_unavailable", name, resp.StatusCode, resp.Header.Get("tw-error"), body)
		}
		var m struct{ Code, Detail string }
		if err := json.Unmarshal([]byte(body), &m); err != nil || m.Code != "upstream_unavailable" || m.Detail == "" {
			t.Fatalf("%s: body %s (want JSON with code upstream_unavailable and a detail)", name, body)
		}
		if strings.Contains(m.Detail, "/") {
			t.Fatalf("%s: detail %q has a path", name, m.Detail)
		}
		for _, s := range append(secrets, "dial unix", "ingress.sock", stateDir, "operator", workload) {
			if strings.Contains(body, s) {
				t.Fatalf("%s: body leaks %q: %s", name, s, body)
			}
		}
		// The request record keeps the upstream's code for the audit.
		if r := <-e.recs; r.Status != 503 || r.Code != "upstream_unavailable" {
			t.Fatalf("%s: record %+v, want status 503 code upstream_unavailable", name, r)
		}
	}

	// 1. UnixUpstream with no socket: its dial error names the path.
	resp, body := do(t, c, "GET", e.url("/hook"), nil, nil)
	generic("dial error", resp, body)
	if l := logs.String(); !strings.Contains(l, sock) || !strings.Contains(l, "upstream_unavailable") {
		t.Fatalf("host log lacks the withheld detail (the socket path): %s", l)
	}
	// A browser gets the HTML page, as bare.
	resp, body = do(t, c, "GET", e.url("/hook"), nil, map[string]string{"Accept": "text/html"})
	if resp.StatusCode != 503 || !strings.Contains(resp.Header.Get("content-type"), "text/html") ||
		strings.Contains(body, "ingress.sock") || strings.Contains(body, "operator") {
		t.Fatalf("html: %d %q %s", resp.StatusCode, resp.Header.Get("content-type"), body)
	}
	<-e.recs

	// 2. hostd's shape (writeAPIError), naming the workload; its headers
	// go with its body.
	setUp(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		w.Header().Set("tw-error", "upstream_unavailable")
		w.Header().Set("x-upstream-only", "1")
		w.WriteHeader(503)
		fmt.Fprintf(w, `{"code":"upstream_unavailable","message":"workload %[1]s has no running instance","detail":"workload %[1]s has no running instance","doc_url":"%[2]supstream_unavailable"}`, workload, netd.DocBase)
	}))
	resp, body = do(t, c, "GET", e.url("/hook"), nil, nil)
	generic("no instance", resp, body, "no running instance")
	if resp.Header.Get("x-upstream-only") != "" {
		t.Fatalf("an upstream header reached the client: %v", resp.Header)
	}

	// 3. The tenant's own 500 is the tenant's: unchanged.
	setUp(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		io.WriteString(w, "tenant error: see /var/app/log")
	}))
	resp, body = do(t, c, "GET", e.url("/hook"), nil, nil)
	if resp.StatusCode != 500 || body != "tenant error: see /var/app/log" || resp.Header.Get("tw-error") != "" {
		t.Fatalf("tenant 500: %d %q %s (want it unchanged)", resp.StatusCode, resp.Header.Get("tw-error"), body)
	}
	if r := <-e.recs; r.Status != 500 || r.Code != "" {
		t.Fatalf("tenant 500 record %+v, want status 500 and no code", r)
	}
}
