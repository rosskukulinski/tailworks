package hostd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// TestAssignSyncDecides (#898): when a tick lists the assignments.
func TestAssignSyncDecides(t *testing.T) {
	t.Parallel()
	var a assignSync
	need := func(want bool, why string) {
		t.Helper()
		if got := a.needed(); got != want {
			t.Fatalf("%s: needed %v, want %v", why, got, want)
		}
	}
	// An older mgmt reports no version: every tick lists.
	a.heartbeat("", false)
	need(true, "no version")
	a.synced()
	a.heartbeat("", false)
	need(true, "no version, listed")
	// A version: list once, then not while it stays.
	a.heartbeat("v1", false)
	need(true, "first version")
	a.synced()
	a.heartbeat("v1", false)
	need(false, "unchanged")
	a.heartbeat("v2", false)
	need(true, "changed")
	a.heartbeat("v2", false)
	need(true, "changed, not listed yet")
	a.synced()
	a.heartbeat("v2", false)
	need(false, "listed v2")
	// mgmt asks.
	a.heartbeat("v2", true)
	need(true, "assignmentsChanged")
	a.synced()
	// A push or a failed heartbeat asks.
	a.invalidate()
	a.heartbeat("v2", false)
	need(true, "invalidated")
	a.synced()
	// The refresh: the AssignmentsRefreshTicks-th heartbeat lists.
	for i := 1; i < AssignmentsRefreshTicks; i++ {
		a.heartbeat("v2", false)
		need(false, "before the refresh")
	}
	a.heartbeat("v2", false)
	need(true, "refresh")
	a.synced()
	a.heartbeat("v2", false)
	need(false, "after the refresh")
}

// TestTickListsOnVersion (#898): the tick lists the assignments after
// the first heartbeat, not while mgmt reports the same version, again
// when it changes, and after a failed heartbeat.
func TestTickListsOnVersion(t *testing.T) {
	t.Parallel()
	var (
		mu      sync.Mutex
		version = "v1"
		fail    bool
		lists   int
	)
	mg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "PUT" && r.URL.Path == "/v1/hosts/h/status":
			if fail {
				w.WriteHeader(503)
				w.Write([]byte(`{"code":"store_unavailable","message":"test mgmt"}`))
				return
			}
			json.NewEncoder(w).Encode(mgmtapi.HeartbeatResponse{Revoke: []string{}, RevokeObjects: []string{}, AssignmentsVersion: version})
		case r.Method == "GET" && r.URL.Path == "/v1/hosts/h/assignments":
			lists++
			w.Write([]byte(`{"items":[]}`))
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{"code":"not_found","message":"test mgmt"}`))
		}
	}))
	t.Cleanup(mg.Close)
	h, _ := ctrHost(t, func(c *Config) { c.Mgmt = &mgmtapi.Client{Base: mg.URL} })
	h.ctx, h.cancel = context.WithCancel(context.Background()) // tick runs without Start
	t.Cleanup(h.cancel)
	listed := func() int {
		mu.Lock()
		defer mu.Unlock()
		return lists
	}
	set := func(f func()) {
		mu.Lock()
		defer mu.Unlock()
		f()
	}
	h.tick()
	h.tick()
	h.tick()
	if n := listed(); n != 1 {
		t.Fatalf("3 ticks at one version listed %d times, want 1", n)
	}
	set(func() { version = "v2" })
	h.tick()
	h.tick()
	if n := listed(); n != 2 {
		t.Fatalf("after a new version: %d listings, want 2", n)
	}
	set(func() { fail = true })
	h.tick() // fails: no listing, but the next good heartbeat lists
	set(func() { fail = false })
	if n := listed(); n != 2 {
		t.Fatalf("a failed heartbeat listed: %d", n)
	}
	h.tick()
	if n := listed(); n != 3 {
		t.Fatalf("after a failed heartbeat: %d listings, want 3", n)
	}
	h.TriggerSync() // a push: the next tick lists
	h.tick()
	if n := listed(); n != 4 {
		t.Fatalf("after a push: %d listings, want 4", n)
	}
	for i := 0; i < AssignmentsRefreshTicks; i++ {
		h.tick()
	}
	if n := listed(); n != 5 {
		t.Fatalf("after %d more ticks: %d listings, want 5 (the refresh)", AssignmentsRefreshTicks, n)
	}
}
