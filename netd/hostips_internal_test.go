package netd

import (
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// TestHostIPsRefresh (#884): the "address of this host" check of both
// egress paths (internetBlocked for the internet, classify for the
// tailnet) sees an address the host acquires after start once the
// refresher's ticker fires, and the refresher stops with the registry. Time
// is virtual (synctest): the address source is injected, so no link
// monitor runs and the ticker alone refreshes.
func TestHostIPsRefresh(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var addrs []netip.Addr
		src := func() []netip.Addr {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(addrs)
		}
		set := func(a ...netip.Addr) {
			mu.Lock()
			addrs = a
			mu.Unlock()
		}
		r, err := New(Config{ControlURL: "http://control.invalid", StateRoot: dir, HostInterfaceAddrs: src})
		if err != nil {
			t.Fatal(err)
		}
		pub := netip.MustParseAddr("203.0.113.9") // the internet path
		ts := netip.MustParseAddr("100.64.0.9")   // the tailnet path
		o := &Object{reg: r}
		if why := r.internetBlocked(pub); why != "" {
			t.Fatalf("before: internetBlocked(%s) = %q, want public", pub, why)
		}
		if code, detail := r.classify(o, ts); code != "" {
			t.Fatalf("before: classify(%s) = %s %q, want a peer", ts, code, detail)
		}

		// The host acquires both. Nothing changes until the ticker fires...
		set(pub, ts)
		time.Sleep(HostIPsRefreshEvery - time.Millisecond)
		synctest.Wait()
		if why := r.internetBlocked(pub); why != "" {
			t.Fatalf("refreshed before the ticker: %q", why)
		}
		// ...then both paths refuse them.
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if why := r.internetBlocked(pub); why != "an address of this host" {
			t.Fatalf("after the ticker: internetBlocked(%s) = %q, want an address of this host", pub, why)
		}
		if code, detail := r.classify(o, ts); code != CodeForbiddenDestination || !strings.Contains(detail, "address of this host") {
			t.Fatalf("after the ticker: classify(%s) = %s %q, want forbidden_destination (an address of this host)", ts, code, detail)
		}

		// Close stops the refresher: the set is frozen, and no goroutine
		// outlives the registry (synctest would report one).
		r.Close()
		set()
		time.Sleep(2 * HostIPsRefreshEvery)
		synctest.Wait()
		if why := r.internetBlocked(pub); why == "" {
			t.Fatal("the refresher ran after Close")
		}
	})
}
