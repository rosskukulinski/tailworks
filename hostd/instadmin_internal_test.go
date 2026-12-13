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

// directTo is inst.direct for a runtime on sock, built as workload.go
// builds it for workerd. read, if not nil, counts the answer bytes hostd
// reads.
func directTo(t *testing.T, sock string, read *atomic.Int64) *http.Client {
	tr := &http.Transport{IdleConnTimeout: netd.UpstreamIdleTimeout, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}
	t.Cleanup(tr.CloseIdleConnections)
	var rt http.RoundTripper = tr
	if read != nil {
		rt = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			resp, err := tr.RoundTrip(r)
			if err == nil {
				resp.Body = countedBody{resp.Body, read}
			}
			return resp, err
		})
	}
	return &http.Client{Timeout: 10 * time.Second, Transport: rt}
}

// TestAdminAnswerCap (#1107): the runtime's answer to an admin request is
// written on the sandboxed side (tenant code shares a Node app's process
// with the platform wrapper, a compromised workerd can answer, a microVM's
// guest is the tenant's), and the health probe asks every instance, so
// hostd reads at most adminAnswerMax+1 bytes of it. An answer of
// adminAnswerMax bytes is whole. A longer one, however long, is a failed
// call, not a truncated answer, even with status 200: admin returns an
// error, and both health probes (waitHealthy at a deploy, watchRecovery
// after a restart) count the instance as not healthy.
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

// TestKillInProcessNoAnswer (#1107): when workerd gives no whole answer to
// the in-process kill, killInProcess retries, then fails, and says why in
// its error and log: the transport error, redacted (netd.Redact) and
// clipped, or an answer over adminAnswerMax, which confirms nothing even
// with status 200.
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
		if !strings.Contains(logs.String(), "object not stopped in workerd") || !strings.Contains(logs.String(), c.want) {
			t.Errorf("%s: the host's log has no %q:\n%s", c.name, c.want, logs.String())
		}
	}
}
