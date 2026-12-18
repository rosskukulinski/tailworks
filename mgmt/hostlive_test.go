package mgmt

import (
	"context"
	"sync"
	"testing"
	"time"
)

// keepStoreHostsLive keeps every host registered in st live, by the real
// clock, until the test ends: a real host heartbeats every few seconds, but
// the fake hosts in these tests register once and never do. Without it a
// host is live only for HostLeaseTTL after it registers, and a test that
// takes longer than that to reach its deploy (a loaded CI runner, many tests
// in parallel) gets 503 no_host "not live" (#183, #541, #661).
//
// It only moves last_seen forward, to the real time, and touches nothing
// else a heartbeat does (leases, live nodes, usage). A pending host
// (last_seen 0: created, never registered) stays pending. A test that moves the
// store clock past HostLeaseTTL (SetClock) still sees its hosts go stale,
// and one that heartbeats at a later store time keeps that time.
//
// newTestEnvWith, newRegEnv and tierTestMgmt call it, so a test using them gets it. The
// returned func stops it early, for a test that compares host rows
// (testEnv.stopHostsLive).
func keepStoreHostsLive(t testing.TB, st *SQLStore) (stop func()) {
	t.Helper()
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(HostLeaseTTL / 10)
		defer tick.Stop()
		for {
			select {
			case <-quit:
				return
			case <-tick.C:
				now := time.Now().UnixMilli()
				st.db.ExecContext(context.Background(), st.q("UPDATE hosts SET last_seen=? WHERE last_seen>0 AND last_seen<?"), now, now)
			}
		}
	}()
	var once sync.Once
	stop = func() { once.Do(func() { close(quit); <-done }) }
	t.Cleanup(stop)
	return stop
}
