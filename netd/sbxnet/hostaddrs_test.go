package sbxnet

import (
	"bufio"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fixedAddrs is a Config.HostAddrs that always returns the same addresses.
func fixedAddrs(s ...string) func() []netip.Addr {
	as := make([]netip.Addr, len(s))
	for i, x := range s {
		as[i] = netip.MustParseAddr(x)
	}
	return func() []netip.Addr { return as }
}

// TestHostAddrsRefresh (#884): the host's own addresses are asked for on
// each check, not snapshotted when the proxy starts, so an address the
// host acquires while a container runs is refused like the rest.
func TestHostAddrsRefresh(t *testing.T) {
	res, dial, dialed := standIn(t)
	var mu sync.Mutex
	var hostAddrs []netip.Addr
	var audits []AuditEvent
	p, err := New(Config{Object: "tn/wl/Box/a", Internet: true, Allow: []string{"allowed.test"}, Resolve: res, Dial: dial,
		HostAddrs: func() []netip.Addr { mu.Lock(); defer mu.Unlock(); return slices.Clone(hostAddrs) },
		Audit:     func(e AuditEvent) { mu.Lock(); audits = append(audits, e); mu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	target := netip.MustParseAddr("203.0.113.7") // what allowed.test resolves to
	if why := p.blocked(target); why != "" {
		t.Fatalf("before: blocked(%s) = %q, want public", target, why)
	}
	a := resolve(t, p, "allowed.test")
	c, ok := flow(t, p, netip.AddrPortFrom(a, 80))
	if !ok {
		t.Fatal("allowlisted flow refused")
	}
	if _, body := httpGet(t, c, "allowed.test", "/one"); !strings.HasPrefix(body, "internet stand-in") {
		t.Fatal(body)
	}

	// The host acquires the address the allowlisted name resolves to.
	mu.Lock()
	hostAddrs = []netip.Addr{target}
	mu.Unlock()
	if why := p.blocked(target); why != "an address of this host" {
		t.Fatalf("after: blocked(%s) = %q, want an address of this host", target, why)
	}
	c, ok = flow(t, p, netip.AddrPortFrom(a, 80))
	if !ok {
		t.Fatal("refused at accept (want: at dial, after resolving)")
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(c, "GET /two HTTP/1.1\r\nHost: allowed.test\r\n\r\n")
	if _, err := http.ReadResponse(bufio.NewReader(c), nil); err == nil {
		t.Fatal("a flow to the host's new address reached the stand-in")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		i := slices.IndexFunc(audits, func(e AuditEvent) bool { return e.Kind == "deny" && e.Code == "forbidden_destination" })
		var denied AuditEvent
		if i >= 0 {
			denied = audits[i]
		}
		mu.Unlock()
		if i >= 0 {
			if !strings.Contains(denied.Detail, "an address of this host") {
				t.Fatalf("deny audit %+v, want the host-address reason", denied)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no forbidden_destination audit for the flow to the host's new address")
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*dialed) != 1 || (*dialed)[0] != "203.0.113.7:80" {
		t.Fatalf("dialled %v, want only the first flow", *dialed)
	}
}
