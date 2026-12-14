package hostd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/netd"
)

var adminHealth = map[string]any{"kind": "admin", "op": "health"}

// runtimeSock serves handler on a unix socket, as a workload's runtime
// serves its ingress socket, and returns the socket's path.
func runtimeSock(t *testing.T, handler http.Handler) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "tw-adm") // short: unix socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "ingress.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: handler}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return sock
}

// countedBody counts the bytes read from an answer's body into n.
type countedBody struct {
	io.ReadCloser
	n *atomic.Int64
}

func (c countedBody) Read(p []byte) (int, error) {
	n, err := c.ReadCloser.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// countedConn counts the bytes read from a connection into n: headers
// and body, as they come off the socket.
type countedConn struct {
	net.Conn
	n *atomic.Int64
}

func (c countedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// dialSock dials the runtime on sock, as workload.go dials workerd's
// ingress socket. read, if not nil, counts the bytes read from the
// connection.
func dialSock(sock string, read *atomic.Int64) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, "unix", sock)
		if err != nil || read == nil {
			return c, err
		}
		return countedConn{c, read}, nil
	}
}

// directTo is inst.direct for a runtime on sock (directClient, as
// workload.go builds it). read, if not nil, counts the bytes hostd reads
// of an answer's body.
func directTo(t *testing.T, sock string, read *atomic.Int64) *http.Client {
	c := directClient(dialSock(sock, nil))
	tr := c.Transport.(*http.Transport)
	t.Cleanup(tr.CloseIdleConnections)
	if read != nil {
		c.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			resp, err := tr.RoundTrip(r)
			if err == nil {
				resp.Body = countedBody{resp.Body, read}
			}
			return resp, err
		})
	}
	return c
}

// TestAdminAnswerCap (#1107): the runtime's answer to an admin request is
// written on the sandboxed side (tenant code shares a Node app's process
// with the platform wrapper, a compromised workerd can answer, a microVM's
// guest is the tenant's), and the health probe asks every instance, so
// admin reads at most adminAnswerMax+1 bytes of it (counted on the body;
// what net/http discards after Close is bounded apart, see
// runtimeDrainMax). An answer of adminAnswerMax bytes is whole. A longer
// one, however long, is a failed call, not a truncated answer, even with
// status 200: admin returns an error, and both health probes (waitHealthy
// at a deploy, watchRecovery after a restart) count the instance as not
// healthy.
func TestAdminAnswerCap(t *testing.T) {
	t.Parallel()
	var size atomic.Int64 // the length of the runtime's answer
	var probes atomic.Int32
	sock := runtimeSock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_tw/admin" || !strings.Contains(r.Header.Get(netd.HeaderCF), `"op":"health"`) {
			t.Errorf("fake runtime: unexpected %s %s", r.URL.Path, r.Header.Get(netd.HeaderCF))
		}
		probes.Add(1)
		chunk := bytes.Repeat([]byte("x"), 32<<10)
		for n := size.Load(); n > 0; n -= int64(len(chunk)) {
			if n < int64(len(chunk)) {
				chunk = chunk[:n]
			}
			if _, err := w.Write(chunk); err != nil {
				return // hostd hung up
			}
		}
	}))
	var read atomic.Int64
	inst := &instance{w: &workload{name: "probe"}, dir: t.TempDir(), direct: directTo(t, sock, &read)}

	size.Store(adminAnswerMax)
	if code, b, err := inst.admin(adminHealth); err != nil || code != 200 || len(b) != adminAnswerMax {
		t.Fatalf("an answer of adminAnswerMax bytes: %d, %d bytes, %v; want 200 and all of it", code, len(b), err)
	}
	if err := inst.waitHealthy(10 * time.Second); err != nil {
		t.Fatalf("waitHealthy, the answer at the cap: %v", err)
	}

	for _, n := range []int64{adminAnswerMax + 1, 16 << 20} {
		size.Store(n)
		read.Store(0)
		code, b, err := inst.admin(adminHealth)
		if err == nil || code != 0 || b != nil {
			t.Errorf("an answer of %d bytes: %d, %d bytes, %v; want 0, no answer and an error", n, code, len(b), err)
		} else if want := fmt.Sprintf("over %d bytes (status 200)", adminAnswerMax); !strings.Contains(err.Error(), want) {
			t.Errorf("an answer of %d bytes: %v, want %q", n, err, want)
		}
		if got := read.Load(); got > adminAnswerMax+1 {
			t.Errorf("an answer of %d bytes: hostd read %d bytes of it, want at most %d", n, got, adminAnswerMax+1)
		}
	}

	// waitHealthy (a deploy): never healthy. The deadline only ends the
	// wait; a slow runner probes fewer times, with the same result.
	size.Store(adminAnswerMax + 1)
	if err := inst.waitHealthy(300 * time.Millisecond); err == nil || !strings.Contains(err.Error(), "did not become healthy") {
		t.Fatalf("waitHealthy, the answer over the cap: %v; want did not become healthy", err)
	}

	// watchRecovery (a restarted workerd): not recovered while the answer
	// is over the cap; it keeps asking until the workerd exits again.
	h := &Host{ctx: context.Background(), log: slog.New(slog.DiscardHandler)}
	w := &workload{h: h, name: "probe", deploymentID: "d1", status: statusCrashloop}
	restarted := &instance{h: h, w: w, depID: "d1", dir: t.TempDir(), direct: inst.direct, exited: make(chan struct{})}
	w.active = restarted
	watch := func(stop func()) {
		t.Helper()
		done := make(chan struct{})
		go func() {
			defer close(done)
			restarted.watchRecovery()
		}()
		if stop != nil {
			stop()
		}
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Fatal("watchRecovery did not return")
		}
	}
	status := func() string {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.status
	}
	probes.Store(0)
	watch(func() {
		for deadline := time.Now().Add(10 * time.Second); probes.Load() < 3; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Errorf("watchRecovery asked %d times in 10 s, want 3", probes.Load())
				break
			}
		}
		close(restarted.exited)
	})
	if st := status(); st != statusCrashloop {
		t.Fatalf("watchRecovery, the answer over the cap: status %q, want %q", st, statusCrashloop)
	}
	size.Store(adminAnswerMax)
	restarted.mu.Lock()
	restarted.exited = make(chan struct{})
	restarted.mu.Unlock()
	watch(nil)
	if st := status(); st != "active" {
		t.Fatalf("watchRecovery, the answer at the cap: status %q, want active", st)
	}
}

// TestAdminRefused (#1107): when the runtime's socket refuses the
// connection (the runtime exited and left its socket behind), admin
// returns that error. It used to return 0 and no error, so the cause was
// lost.
func TestAdminRefused(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("", "tw-adm") // short: unix socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "ingress.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	ln.Close() // the socket stays, and nothing accepts on it
	inst := &instance{w: &workload{name: "probe"}, dir: t.TempDir(), direct: directTo(t, sock, nil)}
	code, b, err := inst.admin(adminHealth)
	if !errors.Is(err, syscall.ECONNREFUSED) || code != 0 || b != nil {
		t.Fatalf("admin on a socket that refuses: %d, %q, %v; want 0, no answer and connection refused", code, b, err)
	}
	t.Logf("admin: %v", err)
}

// TestAdminHeaderCap (#1107): hostd's clients of the runtime read at most
// runtimeHeaderMax of an answer's headers (net/http's default is 10 MiB),
// and the runtime writes its headers as freely as its body. An answer
// with longer headers is an error, whatever its status: from admin on
// inst.direct, from the intercept client, and from a Node app's
// inst.direct, a bounded copy of the transport its ingress keeps. The
// ingress passes on longer headers, up to netd.UpstreamHeaderMax
// (TestNodeIngressHeaderCap).
func TestAdminHeaderCap(t *testing.T) {
	t.Parallel()
	var pad atomic.Int64 // the length of the answer's X-Pad header
	sock := runtimeSock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Pad", strings.Repeat("x", int(pad.Load())))
		w.Write([]byte(`{"ok":true}`))
	}))
	var read atomic.Int64
	inst := &instance{w: &workload{name: "hdr"}, dir: t.TempDir(), direct: directClient(dialSock(sock, &read))}
	t.Cleanup(inst.direct.CloseIdleConnections)

	pad.Store(32 << 10)
	if code, b, err := inst.admin(adminHealth); err != nil || code != 200 || string(b) != `{"ok":true}` {
		t.Fatalf("headers of 32 KiB: %d, %q, %v; want 200 and the answer", code, b, err)
	}
	pad.Store(1 << 20)
	read.Store(0)
	code, b, err := inst.admin(adminHealth)
	if err == nil || code != 0 || b != nil {
		t.Fatalf("headers of 1 MiB: %d, %q, %v; want 0, no answer and an error", code, b, err)
	}
	t.Logf("admin: %v", err)
	if n := read.Load(); n > runtimeHeaderMax+4<<10 {
		t.Errorf("headers of 1 MiB: hostd read %d bytes of the connection, want at most about %d", n, runtimeHeaderMax)
	}

	// The intercept client (ADR-032 D4) streams, with its own transport.
	ic := inst.interceptClient()
	t.Cleanup(ic.CloseIdleConnections)
	req, _ := http.NewRequest("GET", "http://platform/", nil)
	if resp, err := ic.Do(req); err == nil {
		resp.Body.Close()
		t.Errorf("intercept client, headers of 1 MiB: %d, want an error", resp.StatusCode)
	}

	// The Node app's inst.direct is a copy of its ingress's transport with
	// the bound (boundHeaders). The ingress passes the app's answer on, with
	// headers up to netd.UpstreamHeaderMax, as netd's proxy to workerd does.
	pad.Store(512 << 10)
	ingress := nodeTransport(dialSock(sock, nil))
	t.Cleanup(ingress.CloseIdleConnections)
	direct := &http.Client{Timeout: 10 * time.Second, Transport: boundHeaders(ingress)}
	t.Cleanup(direct.CloseIdleConnections)
	if resp, err := direct.Get("http://app/health"); err == nil {
		resp.Body.Close()
		t.Errorf("Node app's inst.direct, headers of 512 KiB: %d, want an error", resp.StatusCode)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second, Transport: ingress}).Get("http://app/")
	if err != nil {
		t.Fatalf("Node ingress, headers of 512 KiB: %v; want the answer passed on", err)
	}
	resp.Body.Close()
	if n := len(resp.Header.Get("X-Pad")); n != 512<<10 {
		t.Errorf("Node ingress: an X-Pad header of %d bytes, want %d", n, 512<<10)
	}
}

// TestProbeDrainCap (#1107): hostd reads at most runtimeDrainMax of an
// answer it only discards before it closes it (counted on the body): the
// service probe's (the admin health op, or a Node app's health path),
// waitNodeHealthy's, and the rest of a Node cron answer after the first
// KiB. So a runtime can't keep hostd reading at full speed until the
// timeout. What hostd makes of the answer is unchanged.
func TestProbeDrainCap(t *testing.T) {
	t.Parallel()
	sock := runtimeSock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cron-fail" {
			w.WriteHeader(500)
			w.Write([]byte("cron failed\n"))
		}
		chunk := bytes.Repeat([]byte("x"), 32<<10)
		for n := 0; n < 16<<20; n += len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				return // hostd hung up
			}
		}
	}))
	var read atomic.Int64
	check := func(what string, max int64) {
		t.Helper()
		if n := read.Swap(0); n > max {
			t.Errorf("%s: hostd read %d bytes of an answer of 16 MiB, want at most %d", what, n, max)
		}
	}
	ctx := context.Background()

	wd := &instance{w: &workload{name: "wd"}, dir: t.TempDir(), direct: directTo(t, sock, &read)}
	if !wd.probe(ctx) {
		t.Error("probe, workerd: not healthy, want healthy (status 200)")
	}
	check("probe, workerd", runtimeDrainMax)

	h := &Host{}
	w := &workload{h: h, name: "node"}
	app := &bundle.App{Node: &bundle.NodeApp{Health: "/health", CronPaths: map[string]string{"* * * * *": "/cron", "0 * * * *": "/cron-fail"}}}
	node := &instance{h: h, w: w, depID: "d1", dir: t.TempDir(), app: app, node: &nodeProc{key: []byte("k"), started: time.Now()}, direct: directTo(t, sock, &read)}
	if !node.probe(ctx) {
		t.Error("probe, Node app: not healthy, want healthy (any answer)")
	}
	check("probe, Node app", runtimeDrainMax)
	if err := node.waitNodeHealthy(10 * time.Second); err != nil {
		t.Errorf("waitNodeHealthy: %v", err)
	}
	check("waitNodeHealthy", runtimeDrainMax)
	res, err := h.invokeNodeCron(ctx, w, node, "* * * * *", time.Now(), time.Minute)
	if err != nil || res.Outcome != "ok" {
		t.Errorf("Node cron, 200: %+v, %v; want ok", res, err)
	}
	check("Node cron, 200", 1<<10+runtimeDrainMax)
	res, err = h.invokeNodeCron(ctx, w, node, "0 * * * *", time.Now(), time.Minute)
	if err != nil || res.Outcome != "exception" || !strings.HasPrefix(res.Error, "GET /cron-fail answered 500: cron failed") {
		t.Errorf("Node cron, 500: %+v, %v; want an exception that quotes the answer", res, err)
	}
	check("Node cron, 500", 1<<10+runtimeDrainMax)
}

// TestKillInProcessNoAnswer (#1107): when workerd gives no whole answer to
// the in-process kill, killInProcess retries, then fails, and says why in
// its error and log: the transport error, redacted (netd.Redact) and
// clipped, or an answer over adminAnswerMax, which confirms nothing even
// with status 200. A refusal's answer is quoted redacted and clipped too,
// with what doesn't print replaced.
func TestKillInProcessNoAnswer(t *testing.T) {
	old := killInProcessBackoff
	killInProcessBackoff = []time.Duration{time.Millisecond}
	t.Cleanup(func() { killInProcessBackoff = old })
	secret := "tskey-" + "auth-kFAKE1107CNTRL-" + strings.Repeat("x", 24) // split: scripts/check-secrets.sh
	for _, c := range []struct {
		name   string
		answer roundTripFunc
		want   string
	}{
		{"transport", func(*http.Request) (*http.Response, error) {
			return nil, errors.New("dial unix /run/" + secret + "/ingress.sock: connect: " + strings.Repeat("connection refused; ", 200))
		}, "/run/tskey-[REDACTED]/ingress.sock: connect: connection refused"},
		{"over-cap", func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"pad":"` + strings.Repeat("x", adminAnswerMax) + `"}`))}, nil
		}, fmt.Sprintf("the runtime's admin answer is over %d bytes (status 200)", adminAnswerMax)},
		{"refused", func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader("\x1b[2J\x1b]0;pwned\x07 " + secret + "\r\nforged: line \u202eevil " + strings.Repeat("y", 4000)))}, nil
		}, "workerd answered 500 ?[2J?]0;pwned? tskey-[REDACTED]??forged: line ?evil yyy"},
	} {
		var logs bytes.Buffer
		h := &Host{workloads: map[string]*workload{}, log: slog.New(slog.NewTextHandler(&logs, nil))}
		w := &workload{h: h, tenantID: "tn", name: "probe"}
		h.workloads["tn/probe"] = w
		var calls atomic.Int32
		w.active = &instance{h: h, w: w, direct: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			return c.answer(r)
		})}}
		o := &object{ID: "obj_c", TenantID: "tn", Workload: "probe", Class: "Probe", Name: "c"}
		err := h.killInProcess(o, "test kill")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error with %q", c.name, err, c.want)
			continue
		}
		if n := calls.Load(); n != 2 {
			t.Errorf("%s: %d kill attempts, want 2 (one retry)", c.name, n)
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(logs.String(), secret) {
			t.Errorf("%s: the key reached the error or the log: %v\n%s", c.name, err, logs.String())
		}
		if len(err.Error()) > 600 {
			t.Errorf("%s: an error of %d bytes", c.name, len(err.Error()))
		}
		if i := strings.IndexFunc(err.Error(), func(r rune) bool { return !unicode.IsPrint(r) }); i >= 0 {
			t.Errorf("%s: the error has a character that doesn't print at byte %d: %q", c.name, i, err)
		}
		if !strings.Contains(logs.String(), "object not stopped in workerd") || !strings.Contains(logs.String(), c.want) {
			t.Errorf("%s: the host's log has no %q:\n%s", c.name, c.want, logs.String())
		}
	}
}
