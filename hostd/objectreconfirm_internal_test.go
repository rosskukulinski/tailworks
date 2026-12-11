package hostd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// reconfirmHost is a host with workload "rc" (deployment dp_1, active) and
// its entry object o_old, kept from an earlier deployment (not live).
// mgmt answers CreateObject with answer; calls counts the calls.
func reconfirmHost(t *testing.T, answer func(w http.ResponseWriter)) (*Host, *workload, *object, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	mg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		if r.Method == "POST" && r.URL.Path == "/v1/objects" {
			calls.Add(1)
			answer(w)
			return
		}
		w.WriteHeader(404)
		w.Write([]byte(`{"code":"not_found","message":"test mgmt"}`))
	}))
	t.Cleanup(mg.Close)
	h, _ := ctrHost(t, func(c *Config) { c.Mgmt = &mgmtapi.Client{Base: mg.URL} })
	w := &workload{h: h, tenantID: "tn", name: "rc", status: "active", deploymentID: "dp_1", tenant: &tenant{id: "tn"}}
	o := &object{ID: "o_old", NetdID: netdIDFor("o_old"), TenantID: "tn", Workload: "rc", Name: "rc", Hostname: "rc", Status: statusPending, readyCh: make(chan struct{})}
	h.mu.Lock()
	h.workloads["tn/rc"] = w
	h.objects[o.ID] = o
	h.byNetd[o.NetdID] = o
	h.byKey[o.key()] = o
	h.mu.Unlock()
	return h, w, o, calls
}

// mgmt still has the object: ensure keeps it, and asks only once per
// deployment.
func TestReconfirmSameObject(t *testing.T) {
	t.Parallel()
	h, w, old, calls := reconfirmHost(t, func(w http.ResponseWriter) {
		w.Write([]byte(`{"objectID":"o_old","status":"ready","hostname":"rc"}`))
	})
	for range 2 {
		o, err := h.ensure(context.Background(), w, "", "rc", nil, nil, "")
		if err != nil || o != old {
			t.Fatalf("ensure = %v, %v; want the local object", o, err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("mgmt asked %d times; want once for the deployment", n)
	}
	w.mu.Lock()
	w.deploymentID = "dp_2"
	w.mu.Unlock()
	if _, err := h.ensure(context.Background(), w, "", "rc", nil, nil, ""); err != nil {
		t.Fatal(err)
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("mgmt asked %d times after a new deployment; want 2", n)
	}
}

// mgmt purged the object (an undeploy) and makes a new one: the stale local
// object goes (#593).
func TestReconfirmPurgedObject(t *testing.T) {
	t.Parallel()
	h, w, old, _ := reconfirmHost(t, func(w http.ResponseWriter) {
		w.WriteHeader(202)
		w.Write([]byte(`{"objectID":"o_new","status":"pending","hostname":"rc"}`))
	})
	o, err := h.ensure(context.Background(), w, "", "rc", nil, nil, "")
	if err != nil || o == nil || o.ID != "o_new" {
		t.Fatalf("ensure = %v, %v; want mgmt's new object", o, err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.objects["o_old"] != nil || h.byNetd[old.NetdID] != nil || h.byKey[old.key()] != o {
		t.Fatal("the stale object is still in the host's tables")
	}
	if !old.terminal() {
		t.Fatalf("stale object status %q; want killed", old.Status)
	}
}

// mgmt down (5xx, or no answer): the local object restarts from local
// state (fail-static).
func TestReconfirmMgmtDown(t *testing.T) {
	t.Parallel()
	h, w, old, _ := reconfirmHost(t, func(w http.ResponseWriter) {
		w.WriteHeader(503)
		w.Write([]byte(`{"code":"store_unavailable","message":"test mgmt"}`))
	})
	if o, err := h.ensure(context.Background(), w, "", "rc", nil, nil, ""); err != nil || o != old {
		t.Fatalf("ensure = %v, %v; want the local object", o, err)
	}

	h2, w2, old2, _ := reconfirmHost(t, func(w http.ResponseWriter) {})
	h2.mgmt = &mgmtapi.Client{Base: "http://127.0.0.1:1"} // nothing listens
	if o, err := h2.ensure(context.Background(), w2, "", "rc", nil, nil, ""); err != nil || o != old2 {
		t.Fatalf("ensure with mgmt unreachable = %v, %v; want the local object", o, err)
	}
}

// mgmt's own refusal (a killed identity) is returned, not papered over.
func TestReconfirmKilled(t *testing.T) {
	t.Parallel()
	h, w, _, _ := reconfirmHost(t, func(w http.ResponseWriter) {
		w.WriteHeader(410)
		w.Write([]byte(`{"code":"killed","message":"test mgmt"}`))
	})
	if _, err := h.ensure(context.Background(), w, "", "rc", nil, nil, ""); err == nil {
		t.Fatal("ensure succeeded; want mgmt's killed")
	}
}
