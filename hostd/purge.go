package hostd

import (
	"sync"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// purger keeps the host's books on purges (#911): the deleted tenants
// (tenantpurge.go) and forgotten workloads (workloadpurge.go) whose purge
// is running here, or is done and reported to mgmt until it acknowledges
// it, and the workloads the last assignment sync no longer listed
// (statusunassigned.go). The purges themselves are Host methods that stop
// objects and workloads under h.mu. The zero value is ready.
//
// Lock order: h.mu, then purger.mu. purger.mu is a leaf lock: a purger
// method takes no other lock, calls nothing in Host and doesn't block, so
// it may be called with h.mu held or without.
//
// Nothing here has to change together with h.mu-guarded state. The purge
// books were never under h.mu (each had its own mutex). The unassigned set
// was: setStatusUnassigned computes it from h.workloads and still stores
// it in that same h.mu hold, so two syncs can't store their sets out of
// order. dropStatusUnassigned reads it alone, to filter a status built in
// an earlier h.mu hold.
type purger struct {
	mu sync.Mutex

	// tenantpurge.go: deleted tenants' local state.
	tenants purgeSet[string]

	// workloadpurge.go: forgotten workloads' local state.
	workloads purgeSet[mgmtapi.WorkloadPurge]

	// statusunassigned.go: workloads the last sync found no longer
	// assigned (#835). Replaced whole, never changed in place.
	statusUnassigned map[string]bool
}

// purgeSet tracks purges in flight and done (zero value ready). purger.mu
// guards it.
type purgeSet[K comparable] struct {
	running map[K]bool
	purged  map[K]bool // done, not yet acknowledged by mgmt
}

// start takes what a heartbeat reply lists: it drops the reports mgmt has
// acknowledged (purged, no longer listed), marks running each listed
// purge not already running or done, and returns those for the caller to
// run, then end.
func (s *purgeSet[K]) start(ks []K) []K {
	want := map[K]bool{}
	for _, k := range ks {
		want[k] = true
	}
	for k := range s.purged {
		if !want[k] {
			delete(s.purged, k) // acknowledged
		}
	}
	var started []K
	for _, k := range ks {
		if s.running[k] || s.purged[k] {
			continue
		}
		if s.running == nil {
			s.running = map[K]bool{}
		}
		s.running[k] = true
		started = append(started, k)
	}
	return started
}

// end records that a purge start returned has finished: done, and
// reported until acknowledged, unless it failed (the next reply that
// lists it starts it again).
func (s *purgeSet[K]) end(k K, err error) {
	delete(s.running, k)
	if err == nil {
		if s.purged == nil {
			s.purged = map[K]bool{}
		}
		s.purged[k] = true
	}
}

// done lists the purges to report in the next heartbeat.
func (s *purgeSet[K]) done() []K {
	out := make([]K, 0, len(s.purged))
	for k := range s.purged {
		out = append(out, k)
	}
	return out
}

// startTenantPurges is purgeSet.start for the deleted tenants a heartbeat
// reply lists.
func (p *purger) startTenantPurges(ids []string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tenants.start(ids)
}

// endTenantPurge is purgeSet.end for a deleted tenant.
func (p *purger) endTenantPurge(id string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tenants.end(id, err)
}

// purgedTenants lists the purged tenants to report in the next heartbeat.
func (p *purger) purgedTenants() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tenants.done()
}

// startWorkloadPurges is purgeSet.start for the forgotten workloads a
// heartbeat reply lists.
func (p *purger) startWorkloadPurges(ps []mgmtapi.WorkloadPurge) []mgmtapi.WorkloadPurge {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.workloads.start(ps)
}

// endWorkloadPurge is purgeSet.end for a forgotten workload.
func (p *purger) endWorkloadPurge(wp mgmtapi.WorkloadPurge, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.workloads.end(wp, err)
}

// purgedWorkloads lists the purged workloads to report in the next
// heartbeat.
func (p *purger) purgedWorkloads() []mgmtapi.WorkloadPurge {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.workloads.done()
}

// setUnassigned records the workloads ("<tenant>/<workload>") the last
// successful assignment sync did not list.
func (p *purger) setUnassigned(un map[string]bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.statusUnassigned = un
}

// unassigned is the set setUnassigned recorded last (nil before the first
// sync). It is never changed in place, so the caller may read it after
// the lock is released.
func (p *purger) unassigned() map[string]bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.statusUnassigned
}
