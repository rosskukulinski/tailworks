package hostd_test

import (
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	"tailscale.com/tailcfg"
)

// TestWorkersKVRetiredJournal (ADR-060 I.12): once a KV namespace's
// journal is retired (handed over to replicated DO storage), a host that
// runs the workload with only mgmt's journal must not serve its local
// copy, which may be any amount behind the bucket's. Unlike a journal that
// is merely unreachable (TestWorkersKVMove: reads fail static), reads and
// writes both fail with store_replicated.
func TestWorkersKVRetiredJournal(t *testing.T) {
	t.Parallel()
	s := startSuiteCapsOpts(t, fakemgmt.Config{}, tailcfg.PeerCapMap{nettest.TestCap: []tailcfg.RawMessage{nettest.TestCapValue}}, nil)
	e := s.e
	dep := e.Deploy(hostdtest.Fixture("kv"), "kv", nil)
	wl := e.WaitActive("kv", dep, 60*time.Second)
	s.waitPeer(wl.IP)
	c := &kvCaller{t: t, s: s, ip: wl.IP}
	const W = "/op"
	c.must(W, "KV", "put", "a", "1")
	eq(t, "before", c.must(W, "KV", "get", "a"), "1")

	if !e.FM.RetireStore(e.TenantID, "kv", "kv", "main") {
		t.Fatal("no KV store to retire")
	}
	// hostd restarts: the object has synced on this host before, so with
	// an unreachable journal it would serve "1". A retired one must not.
	e.Restart()
	wl = e.WaitActive("kv", dep, 60*time.Second)
	s.waitPeer(wl.IP)
	c.ip = wl.IP
	c.fails("store_replicated", W, "KV", "get", "a")
	c.fails("store_replicated", W, "KV", "put", "b", "2")
}
