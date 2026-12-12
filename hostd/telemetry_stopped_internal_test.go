package hostd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/internal/obs"
)

// An undeployed (stopped) workload keeps its old epoch, but hostd no
// longer asks mgmt for its export config: each ask was refused and
// audited as a lease_lost deny once a minute (#838). A redeploy at a new
// epoch asks again.
func TestTelemetryStoppedWorkloadNotRefreshed(t *testing.T) {
	t.Parallel()
	var (
		mu     sync.Mutex
		held   int64 // the epoch the fake mgmt's lease is held at
		epochs []int64
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/tenants/tnA/workloads/web/telemetry-grants" {
			http.NotFound(w, r)
			return
		}
		epoch, _ := strconv.ParseInt(r.URL.Query().Get("epoch"), 10, 64)
		mu.Lock()
		epochs = append(epochs, epoch)
		ok := epoch == held
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if !ok {
			w.Header().Set("Tw-Error", mgmtapi.CodeLeaseLost)
			w.WriteHeader(409)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": mgmtapi.CodeLeaseLost, "message": "lease not held"})
			return
		}
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(mgmtapi.TelemetryGrant{TenantID: "tnA", Workload: "web", Epoch: epoch,
			OTLP: &mgmtapi.OTLPExport{Endpoint: "http://otel:4318", Signals: obs.AllSignals}})
	}))
	t.Cleanup(srv.Close)
	h, w := telHost(t, TelemetryOptions{})
	c, err := mgmtapi.NewClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	h.mgmt = c
	e := h.tel.exporterOf(w)
	// settle waits for the refresh in flight (if any) to finish.
	settle := func() {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			e.mu.Lock()
			f := e.fetching
			e.mu.Unlock()
			if !f {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("telemetry refresh still in flight")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	calls := func() []int64 {
		mu.Lock()
		defer mu.Unlock()
		return append([]int64(nil), epochs...)
	}
	deploy := func(epoch int64) {
		mu.Lock()
		held = epoch
		mu.Unlock()
		w.mu.Lock()
		w.epoch, w.status, w.active = epoch, "active", &instance{w: w, dir: h.cfg.DataDir}
		w.mu.Unlock()
		h.tel.workloadStarted(w)
		settle()
	}

	deploy(1)
	if got := calls(); len(got) != 1 || got[0] != 1 {
		t.Fatalf("grant calls after deploy = %v, want [1]", got)
	}
	if h.tel.exporter(w) == nil {
		t.Fatal("no exporter after a deploy with an export config")
	}

	// tw undeploy: mgmt drops the lease; hostd's undeploy stops the
	// workload but keeps its entry and epoch (#835).
	mu.Lock()
	held = 0
	mu.Unlock()
	w.mu.Lock()
	w.active, w.status, w.err = nil, "stopped", "lease revoked"
	w.mu.Unlock()
	for range 3 {
		h.tel.refreshAll()
		settle()
	}
	if got := calls(); len(got) != 1 {
		t.Fatalf("grant calls for a stopped workload = %v, want none after the first", got)
	}
	if h.tel.exporter(w) != nil {
		t.Fatal("a stopped workload still exports")
	}

	// A redeploy at a new epoch fetches again, and refreshes keep going.
	deploy(2)
	h.tel.refreshAll()
	settle()
	if got := calls(); len(got) != 3 || got[1] != 2 || got[2] != 2 {
		t.Fatalf("grant calls after redeploy = %v, want [1 2 2]", got)
	}
	if h.tel.exporter(w) == nil {
		t.Fatal("no exporter after the redeploy")
	}
}
