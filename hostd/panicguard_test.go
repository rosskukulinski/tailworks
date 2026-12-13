//go:build twtestpanic

package hostd_test

import (
	"bytes"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/netd"
)

// lockedBuffer is a bytes.Buffer the host's log can write from any goroutine.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// panicCount reads tw_host_panics_total for one series off the host's
// registry (0 when the series does not exist yet).
func panicCount(t *testing.T, h *hostd.Host, tenantID, workload, role string) float64 {
	t.Helper()
	var b strings.Builder
	if err := h.Metrics().WritePrometheus(&b); err != nil {
		t.Fatal(err)
	}
	prefix := `tw_host_panics_total{tw_tenant_id="` + tenantID + `",tw_workload="` + workload + `",tw_role="` + role + `"} `
	for _, line := range strings.Split(b.String(), "\n") {
		if v, ok := strings.CutPrefix(line, prefix); ok {
			f, err := strconv.ParseFloat(v, 64)
			if err != nil {
				t.Fatalf("%s: %v", line, err)
			}
			return f
		}
	}
	return 0
}

// TestPanicIsolation (issue #896, audit finding A-01): a panic in a
// goroutine that serves one tenant ends that goroutine, not the host. Two
// tenants share the host (tenant A's "probe", tenant B's "probeb"); the
// twtestpanic build's hook (testpanic_hook.go) panics in tenant B's
// goroutines, one role at a time:
//
//   - ingress: B's request is answered 500 internal, A's next request is
//     200, and B serves again once the hook is disarmed;
//   - host-api: B's platform worker's tail POST panics; B's own request
//     still succeeds;
//   - supervisor: B's workerd is killed; the restart's recovery watcher
//     panics; the restarted workerd serves anyway.
//
// Each panic is one count of tw_host_panics_total with B's tenant ID,
// workload and the role, and one ERROR log line naming them. Afterwards
// the host is not fenced and still deploys (its heartbeat and assignment
// loop never stopped).
func TestPanicIsolation(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	var logBuf lockedBuffer
	logger := slog.New(netd.NewRedactingHandler(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	s := startSuiteCapsOpts(t, fakemgmt.Config{}, nil, func(o *hostdtest.Options) {
		o.Logger = logger
		// Two tenants' process-tier workloads on one host without a
		// sandbox: this test is about process fate, not tenant isolation
		// (TestMultiTenant is), as the FMEA panic nemesis does.
		o.InsecureSharedHost = true
	})
	ea := s.e
	eb := ea.AddTenant(mgmtapi.Tenant{Tailnet: "ttest.ts.net", ControlURL: s.ctl.URL, MintMode: "static"})
	if ea.TenantID == eb.TenantID {
		t.Fatal("tenant IDs collide")
	}
	depA := ea.Deploy(hostdtest.Fixture("probe"), "probe", nil)
	depB := eb.Deploy(hostdtest.Fixture("probe"), "probeb", nil)
	wlA := ea.WaitActive("probe", depA, 60*time.Second)
	wlB := eb.WaitActive("probeb", depB, 60*time.Second)
	s.waitPeer(wlA.IP)
	s.waitPeer(wlB.IP)
	serves := func(ip, who string, within time.Duration) {
		t.Helper()
		deadline := time.Now().Add(within)
		for {
			code, m := s.getJSON("http://" + ip + "/")
			if code == 200 && m["kind"] == "worker" {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: GET / = %d %v", who, code, m)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	serves(wlA.IP, "tenant A", 20*time.Second)
	serves(wlB.IP, "tenant B", 20*time.Second)
	arm := func(role string) { t.Setenv("TW_TEST_PANIC_HOSTD", eb.TenantID+"/"+role) }
	disarm := func() { t.Setenv("TW_TEST_PANIC_HOSTD", "") }
	defer disarm()
	waitCount := func(role string, want float64, within time.Duration) {
		t.Helper()
		deadline := time.Now().Add(within)
		for {
			if n := panicCount(t, ea.Host, eb.TenantID, "probeb", role); n >= want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("tw_host_panics_total{%s} did not reach %v within %v", role, want, within)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	// 1. The ingress handler of tenant B's node panics: that request gets
	// 500 internal; tenant A's next request is served; B serves again
	// once the hook is disarmed.
	arm("ingress")
	code, hdr, body := s.do("GET", "http://"+wlB.IP+"/", nil)
	if code != 500 || hdr.Get(netd.HeaderError) != "internal" {
		t.Fatalf("tenant B with a panicking ingress handler: %d %s %s", code, hdr.Get(netd.HeaderError), body)
	}
	serves(wlA.IP, "tenant A after B's ingress panic", 5*time.Second)
	disarm()
	serves(wlB.IP, "tenant B after the hook is disarmed", 20*time.Second)
	if n := panicCount(t, ea.Host, eb.TenantID, "probeb", "ingress"); n != 1 {
		t.Fatalf("tw_host_panics_total{ingress} = %v, want 1", n)
	}
	if n := panicCount(t, ea.Host, ea.TenantID, "probe", "ingress"); n != 0 {
		t.Fatalf("tenant A has %v recovered panics; its goroutines never panicked", n)
	}

	// 2. B's platform worker reports the request's tail to the host API,
	// which panics: B's own request still succeeds; the panic is counted.
	arm("host-api")
	serves(wlB.IP, "tenant B with a panicking host API", 20*time.Second)
	waitCount("host-api", 1, 15*time.Second)
	disarm()

	// 3. B's workerd is killed; the supervisor restarts it and starts a
	// recovery watcher through guard, where the hook panics. The restart
	// happened anyway (the waiter and onExit ran), so B serves again.
	pid := workloadStatus(t, eb, "probeb").PID
	if pid <= 0 {
		t.Fatalf("tenant B's workload has no pid: %+v", workloadStatus(t, eb, "probeb"))
	}
	arm("supervisor")
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitCount("supervisor", 1, 30*time.Second)
	disarm()
	serves(wlB.IP, "tenant B after its workerd was killed", 30*time.Second)
	serves(wlA.IP, "tenant A after B's supervisor panic", 5*time.Second)

	// The log names the tenant, workload and role of each panic.
	logs := logBuf.String()
	for _, want := range []string{
		"panic recovered",
		"role=ingress",
		"role=host-api",
		"role=supervisor",
		"tenant=" + eb.TenantID,
		"workload=probeb",
		"twtestpanic: injected panic in tenant " + eb.TenantID,
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("host log lacks %q:\n%s", want, logs)
		}
	}
	if strings.Contains(logs, "tenant="+ea.TenantID+" workload=probe ") {
		t.Fatalf("host log attributes a panic to tenant A:\n%s", logs)
	}

	// The host kept its heartbeat and assignment loop: it is not fenced,
	// and a new deployment for tenant A still lands.
	var b strings.Builder
	if err := ea.Host.Metrics().WritePrometheus(&b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "\ntw_platform_host_fenced 0\n") {
		t.Fatalf("host fenced after the panics:\n%s", b.String())
	}
	depA2 := ea.Deploy(hostdtest.Fixture("probe"), "probe2", nil)
	wlA2 := ea.WaitActive("probe2", depA2, 60*time.Second)
	s.waitPeer(wlA2.IP)
	serves(wlA2.IP, "tenant A's second workload", 20*time.Second)
}
