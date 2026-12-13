package hostd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// TestPlatformMetricsFenced (#901): a host whose heartbeats have failed
// for longer than FenceAfter fences its stateful workloads and shows
// tw_platform_host_fenced 1 and the heartbeat's age on /metrics; the next
// heartbeat mgmt answers clears both. The restart counter and the pending
// audit gauge are served alongside.
func TestPlatformMetricsFenced(t *testing.T) {
	t.Parallel()
	var down atomic.Bool
	mg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		switch {
		case down.Load():
			w.WriteHeader(503)
			w.Write([]byte(`{"code":"store_unavailable","message":"test mgmt is down"}`))
		case r.Method == "PUT" && r.URL.Path == "/v1/hosts/h/status":
			json.NewEncoder(w).Encode(mgmtapi.HeartbeatResponse{})
		case r.Method == "GET" && r.URL.Path == "/v1/hosts/h/assignments":
			w.Write([]byte(`{"items":[]}`))
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{"code":"not_found","message":"test mgmt"}`))
		}
	}))
	t.Cleanup(mg.Close)
	const fenceAfter = 2 * time.Second
	h, err := New(Config{HostID: "h", Mgmt: &mgmtapi.Client{Base: mg.URL}, DataDir: t.TempDir(), WorkerdBin: "/bin/true", FenceAfter: fenceAfter})
	if err != nil {
		t.Fatal(err)
	}
	h.ctx, h.cancel = context.WithCancel(context.Background()) // tick runs without Start
	t.Cleanup(h.cancel)
	stateful := stallWorkload(h, "dp", true)

	scrape := func() string {
		var b strings.Builder
		if err := h.tel.reg.WritePrometheus(&b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	gauge := func(body, name string) float64 {
		t.Helper()
		for _, line := range strings.Split(body, "\n") {
			if v, ok := strings.CutPrefix(line, name+" "); ok {
				f, err := strconv.ParseFloat(v, 64)
				if err != nil {
					t.Fatalf("%s: %v", line, err)
				}
				return f
			}
		}
		t.Fatalf("/metrics lacks %s:\n%s", name, body)
		return 0
	}

	// Never heartbeated: not fenced, the age counts from the start.
	body := scrape()
	if gauge(body, "tw_platform_host_fenced") != 0 || gauge(body, "tw_platform_host_heartbeat_age_seconds") > 30 {
		t.Fatalf("fresh host:\n%s", body)
	}

	// mgmt is down and the last answered heartbeat is past FenceAfter.
	down.Store(true)
	h.mu.Lock()
	h.lastHB = time.Now().Add(-fenceAfter - time.Second)
	h.mu.Unlock()
	h.tick()
	body = scrape()
	if gauge(body, "tw_platform_host_fenced") != 1 {
		t.Fatalf("fenced host must show tw_platform_host_fenced 1:\n%s", body)
	}
	if age := gauge(body, "tw_platform_host_heartbeat_age_seconds"); age < fenceAfter.Seconds() {
		t.Fatalf("heartbeat age %v, want ≥ %v", age, fenceAfter.Seconds())
	}
	if st := stateful.statusSnapshot().Status; st != "stopped" {
		t.Fatalf("stateful workload %q after the fence, want stopped", st)
	}

	// mgmt answers again: the fence lifts and the age restarts.
	down.Store(false)
	h.tick()
	body = scrape()
	if gauge(body, "tw_platform_host_fenced") != 0 || gauge(body, "tw_platform_host_heartbeat_age_seconds") > 30 {
		t.Fatalf("after an answered heartbeat:\n%s", body)
	}

	// The other host SLIs are served too.
	if gauge(body, "tw_platform_host_audit_pending") < 0 {
		t.Fatal("audit pending")
	}
	h.tel.restarted(stateful, "workerd")
	h.tel.restarted(stateful, "node")
	h.tel.restarted(stateful, "workerd")
	body = scrape()
	for _, want := range []string{
		`tw_platform_host_restarts_total{tw_tenant_id="tn",tw_workload="dp",tw_process="workerd"} 2`,
		`tw_platform_host_restarts_total{tw_tenant_id="tn",tw_workload="dp",tw_process="node"} 1`,
		`tw_workloads{tw_tenant_id="tn",tw_workload_status="stopped"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("/metrics lacks %s:\n%s", want, body)
		}
	}
	var nilTel *telemetry
	nilTel.restarted(stateful, "workerd") // a Host built without telemetry (tests) is fine
}
