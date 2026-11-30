package hostd

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// rejoinHost is reconfirmHost's host with a Durable Object class node
// Pin/p (o_pin) kept from an earlier deployment as well, and its entry
// node already confirmed for dp_1 (deploy's ensure ran). mgmt answers
// CreateObject for Pin/p with answer.
func rejoinHost(t *testing.T, answer func(w http.ResponseWriter)) (*Host, *workload, *object, *atomic.Int32) {
	t.Helper()
	h, w, entry, calls := reconfirmHost(t, answer)
	if h.ctx == nil { // the rejoin runs on the host's context, set by Start
		h.ctx, h.cancel = context.WithCancel(context.Background())
		t.Cleanup(h.cancel)
	}
	o := &object{ID: "o_pin", NetdID: netdIDFor("o_pin"), TenantID: "tn", Workload: "rc", Class: "Pin", Name: "p", Hostname: "rc-pin-p", Status: statusPending, readyCh: make(chan struct{})}
	h.mu.Lock()
	entry.reconfirmedFor = "dp_1"
	h.objects[o.ID] = o
	h.byNetd[o.NetdID] = o
	h.byKey[o.key()] = o
	h.mu.Unlock()
	return h, w, o, calls
}

var rejoinApp = &bundle.App{Classes: map[string]*bundle.Class{"Pin": {Node: true}}}

// rejoinWait waits for the rejoin's re-confirms to finish.
func rejoinWait(t *testing.T, h *Host, calls *atomic.Int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		h.mu.Lock()
		n := len(h.creating)
		h.mu.Unlock()
		if n == 0 && calls.Load() >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("rejoin: %d re-confirms in flight, mgmt asked %d times; want %d", n, calls.Load(), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// mgmt purged the class node (an undeploy): the rejoin replaces it with
// mgmt's new object instead of restarting the stale one (#684). The entry
// node, confirmed by deploy's ensure, isn't asked about again.
func TestRejoinReconfirmPurged(t *testing.T) {
	t.Parallel()
	h, w, old, calls := rejoinHost(t, func(w http.ResponseWriter) {
		w.WriteHeader(202)
		w.Write([]byte(`{"objectID":"o_new","status":"pending","hostname":"rc-pin-p"}`))
	})
	h.rejoinObjects(w, rejoinApp)
	rejoinWait(t, h, calls, 1)
	if n := calls.Load(); n != 1 {
		t.Fatalf("mgmt asked %d times; want once (the class node only)", n)
	}
	h.mu.Lock()
	o := h.byKey[old.key()]
	gone := h.objects["o_pin"] == nil && h.byNetd[old.NetdID] == nil
	h.mu.Unlock()
	if !gone || o == nil || o.ID != "o_new" {
		t.Fatalf("after the rejoin the identity has %v (stale object gone: %v); want mgmt's new object", o, gone)
	}
	if !old.terminal() {
		t.Fatalf("stale object status %q; want killed", old.Status)
	}
}

// mgmt still has it: the object stays, and the same deployment doesn't ask
// again (neither a second rejoin nor ensure).
func TestRejoinReconfirmSame(t *testing.T) {
	t.Parallel()
	h, w, old, calls := rejoinHost(t, func(w http.ResponseWriter) {
		w.Write([]byte(`{"objectID":"o_pin","status":"ready","hostname":"rc-pin-p"}`))
	})
	h.rejoinObjects(w, rejoinApp)
	rejoinWait(t, h, calls, 1)
	h.rejoinObjects(w, rejoinApp)
	rejoinWait(t, h, calls, 1)
	if o, err := h.ensure(t.Context(), w, "Pin", "p", nil, nil, ""); err != nil || o != old {
		t.Fatalf("ensure = %v, %v; want the local object", o, err)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("mgmt asked %d times; want once for the deployment", n)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.objects["o_pin"] != old || old.reconfirmedFor != "dp_1" {
		t.Fatal("the confirmed object was not kept")
	}
}

// mgmt down: the object stays and restarts from local state (fail-static).
func TestRejoinReconfirmMgmtDown(t *testing.T) {
	t.Parallel()
	h, w, old, calls := rejoinHost(t, func(w http.ResponseWriter) {
		w.WriteHeader(503)
		w.Write([]byte(`{"code":"store_unavailable","message":"test mgmt"}`))
	})
	h.rejoinObjects(w, rejoinApp)
	rejoinWait(t, h, calls, 1)
	h.mu.Lock()
	kept := h.objects["o_pin"] == old && h.byKey[old.key()] == old && !old.terminal()
	h.mu.Unlock()
	if !kept {
		t.Fatal("mgmt unreachable dropped the local object; want it kept")
	}

	h2, w2, old2, _ := rejoinHost(t, func(w http.ResponseWriter) {})
	h2.mgmt = &mgmtapi.Client{Base: "http://127.0.0.1:1"} // nothing listens
	h2.rejoinObjects(w2, rejoinApp)
	rejoinWait(t, h2, &atomic.Int32{}, 0)
	h2.mu.Lock()
	defer h2.mu.Unlock()
	if h2.objects["o_pin"] != old2 || old2.terminal() {
		t.Fatal("mgmt unreachable dropped the local object; want it kept")
	}
}
