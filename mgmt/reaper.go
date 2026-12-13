package mgmt

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// The reaper kills (cascade) every live object past its TTL (ttl_expired),
// every live sub-agent whose parent is dead (parent_dead) and every pool
// node its host never joined (pool_unjoined; poolreap.go). It runs on the
// reaper tick (reaperLoop), Config.ReapInterval apart.
//
// One replica reaps (issue #899). Every replica's tick tries the store
// lease "reaper"; the holder renews it by taking it again, so the other
// replicas' ticks skip, and one pass runs per interval however many
// replicas share the store. A holder that dies loses the lease after
// reapLeaseTicks intervals and another replica's tick takes over; one that
// shuts down releases it (Close), so the handover is immediate. The pass
// reads only live objects, through the objects_status_created index, and
// classifies them in one query that looks each child's parent up by
// primary key (sqlstore_reaper.go) instead of a GetObject per child. Two
// replicas reaping at once (a lease lost mid-pass) is safe: the kill is
// conditional, so each object gets one kill (TestMM_H09_ConcurrentKillOnce).
//
// Blast radius (issue #902). A wrong reap reason (a bug in the TTL math,
// the parent lookup or the pool deadline) would kill every tenant's
// objects in one pass, devices included. So a pass counts its candidates
// per reason first and reaps a reason only when it applies to at most
// ReapMaxKills objects. A reason over the cap is halted: nothing is killed
// for it, the refusal is logged at Error with the count and the oldest
// objects, a reap_halted audit record is written once per episode, and
// GET /v1/status (tw status) reports it until an operator kills those
// objects or raises the cap. The other reasons are unaffected.

// DefaultReapMaxKills is the most objects one reaper pass kills for one
// reason (Config.ReapMaxKills's zero value; tw-mgmt -reap-max-kills). It
// is above one root's spawn fan-out (DefaultMaxLive) and well below a
// tenant's object quota (DefaultMaxObjects). limits.md
const DefaultReapMaxKills = 100

// ReapHaltFix is what an operator does about a halted reap reason.
const ReapHaltFix = "if those objects should die, kill them (tw kill <object>) or raise tw-mgmt -reap-max-kills (-1: no cap); if they should live, the reaper is wrong: keep them and report it with the tw audit --all --kind reap_halted record"

const (
	// reaperLease is the store lease the reaping replica holds.
	reaperLease = "reaper"
	// reapLeaseTicks is the reaper lease's TTL in reap intervals. The
	// holder renews it every tick, so it must outlive a tick that runs
	// late (a slow store), and a dead holder is replaced after this many
	// intervals (ADR-028 "Timing relations", TestTimingRelations).
	reapLeaseTicks = 3
	// reapSampleIDs is how many of a halted reason's objects the log, the
	// audit record and /v1/status name.
	reapSampleIDs = 10
)

// reaperState is this replica's view of the reaper.
type reaperState struct {
	lease   Lease          // the reaper lease as this replica last took it
	holding bool           // this replica's last tick took the lease
	halted  map[string]int // reason → candidates when its reap_halted record was written
}

func (m *Mgmt) reapLeaseTTL() time.Duration { return reapLeaseTicks * m.cfg.ReapInterval }

// ReapMaxKills is the cap in force: Config.ReapMaxKills, or
// DefaultReapMaxKills for 0 (-1: no cap).
func (m *Mgmt) ReapMaxKills() int {
	if m.cfg.ReapMaxKills == 0 {
		return DefaultReapMaxKills
	}
	return m.cfg.ReapMaxKills
}

// reaperLoop is the reaper tick: every ReapInterval, this replica's
// housekeeping (the clock check, the replica registry, device deletes,
// the audit outbox, the pending sweep, retired journals, the object
// gauges), then a reap pass if this replica holds the reaper lease.
func (m *Mgmt) reaperLoop() {
	defer m.wg.Done()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-m.clock.After(m.cfg.ReapInterval):
			m.checkClock()
			if _, err := m.registerReplica(m.ctx); err != nil {
				m.log.Warn("replica registry", "err", err)
			}
			m.sweepDeviceDeletes(m.ctx)
			m.drainAuditOutbox(m.ctx)
			if err := m.sweepPending(m.ctx); err != nil {
				m.log.Warn("pending sweep", "err", err)
			}
			m.purgeRetiredJournals(m.ctx) // storerecover.go
			m.sampleLiveObjects(m.ctx)
			m.reapTick(m.ctx)
		}
	}
}

// sampleLiveObjects feeds tw.platform.objects (metrics_sli.go) on every
// replica's tick: objects by status, one aggregate over the status index.
// Only the lease holder lists candidates, so the gauge can't come from
// the pass any more.
func (m *Mgmt) sampleLiveObjects(ctx context.Context) {
	counts, err := m.store.CountObjects(ctx)
	if err != nil {
		return // the store is the problem; tw.platform.store.errors says so
	}
	sli.observeLiveObjects(counts)
}

// reapTick runs one reap pass if this replica holds, or can take, the
// reaper lease. It reports whether a pass ran.
func (m *Mgmt) reapTick(ctx context.Context) bool {
	if !m.takeReapLease(ctx) {
		return false
	}
	if n, err := m.Reap(ctx); err != nil {
		m.log.Warn("reaper", "err", err)
	} else if n > 0 {
		m.log.Info("reaper killed objects", "n", n)
	}
	return true
}

// takeReapLease takes the reaper lease, or renews it as its holder.
func (m *Mgmt) takeReapLease(ctx context.Context) bool {
	l, err := m.store.AcquireLease(ctx, reaperLease, m.replicaID, m.reapLeaseTTL(), m.now())
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		if !errors.Is(err, ErrLeaseHeld) {
			m.log.Warn("reaper lease", "err", err)
		}
		m.reaper.holding = false
		return false
	}
	m.reaper.lease, m.reaper.holding = l, true
	return true
}

// releaseReapLease hands the reaper lease back on Close, so another
// replica's next tick reaps instead of waiting out the lease.
func (m *Mgmt) releaseReapLease() {
	m.mu.Lock()
	l, holding := m.reaper.lease, m.reaper.holding
	m.reaper.holding = false
	m.mu.Unlock()
	if !holding || l.Holder == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	m.store.ReleaseLease(ctx, l.Name, l.Holder, l.Epoch) // conditional: a no-op once another replica holds it
}

// reapStore classifies live objects for the reaper (SQLStore,
// sqlstore_reaper.go).
type reapStore interface {
	// ReapCounts counts, per reap reason, the live objects it applies to.
	ReapCounts(ctx context.Context, now time.Time) (map[string]int, error)
	// ReapCandidates lists the live objects the given reasons apply to,
	// oldest first; at most limit of them when limit > 0.
	ReapCandidates(ctx context.Context, now time.Time, reasons []string, limit int) ([]ReapCandidate, error)
}

// Reap runs one reaper pass: it kills (cascade) every live object past its
// TTL, every live sub-agent whose parent is dead and every pool node that
// never joined, except for a reason that applies to more than
// ReapMaxKills objects, which it halts (reapHalt). It returns how many
// objects it killed, cascades included. The reaper tick calls it under the
// reaper lease; a direct call (tests, or two replicas at once) is safe too.
func (m *Mgmt) Reap(ctx context.Context) (int, error) {
	rs, ok := m.store.(reapStore)
	if !ok {
		return 0, errors.New("reaper: the store can't classify objects")
	}
	now := m.now()
	counts, err := rs.ReapCounts(ctx, now)
	if err != nil {
		return 0, err
	}
	limit := m.ReapMaxKills()
	var reasons []string
	halted := map[string]int{}
	for reason, n := range counts {
		if limit >= 0 && n > limit {
			halted[reason] = n
			continue
		}
		reasons = append(reasons, reason)
	}
	sort.Strings(reasons)
	m.reapHalt(ctx, rs, now, halted, limit)
	if len(reasons) == 0 {
		return 0, nil
	}
	cands, err := rs.ReapCandidates(ctx, now, reasons, 0) // at most limit per reason, by the counts
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range cands {
		cur, err := m.store.GetObject(ctx, c.ID)
		if err != nil || !cur.Live() {
			continue // killed by an earlier cascade in this pass
		}
		res, err := m.Kill(ctx, c.ID, KillRequest{Cascade: true, Reason: c.Reason, By: "tw-reaper"})
		if err != nil {
			return n, err
		}
		sli.reaperKilled(c.Reason, len(res.Killed)) // metrics_sli.go
		n += len(res.Killed)
	}
	return n, nil
}

// reapHalt records the reasons this pass refused (over the cap) and the
// ones back under it: an Error log line and a reap_halted audit record
// when a reason enters the halted set (its count, the cap and its oldest
// reapSampleIDs objects), an Info line when it leaves.
func (m *Mgmt) reapHalt(ctx context.Context, rs reapStore, now time.Time, halted map[string]int, limit int) {
	m.mu.Lock()
	prev := m.reaper.halted
	m.reaper.halted = halted
	m.mu.Unlock()
	for reason, n := range halted {
		if _, was := prev[reason]; was {
			continue
		}
		ids := reapSample(ctx, rs, now, reason)
		m.log.Error("reaper halted: a reap reason applies to more live objects than one pass may kill; nothing is killed for it",
			"reason", reason, "candidates", n, "maxKills", limit, "objects", ids, "fix", ReapHaltFix)
		m.audit(ctx, AuditRecord{Kind: "reap_halted", ActingFor: "tw-reaper"},
			map[string]any{"reason": reason, "candidates": n, "maxKills": limit, "objects": ids, "fix": ReapHaltFix})
	}
	for reason := range prev {
		if _, still := halted[reason]; !still {
			m.log.Info("reaper resumed: the reason is back under the cap", "reason", reason)
		}
	}
}

// reapSample is the oldest reapSampleIDs objects a reason applies to.
func reapSample(ctx context.Context, rs reapStore, now time.Time, reason string) []string {
	ids := []string{}
	cands, err := rs.ReapCandidates(ctx, now, []string{reason}, reapSampleIDs)
	if err != nil {
		return ids
	}
	for _, c := range cands {
		ids = append(ids, c.ID)
	}
	return ids
}

// ReapHalt is one halted reap reason (ReaperStatus.Halted).
type ReapHalt struct {
	Reason     string   `json:"reason"`
	Candidates int      `json:"candidates"` // live objects the reason applies to
	Objects    []string `json:"objects"`    // the oldest reapSampleIDs of them
}

// ReaperStatus is the "reaper" object of GET /v1/status. Halted is
// computed from the store on each call, so every replica reports the same
// reasons, holder or not.
type ReaperStatus struct {
	OK       bool       `json:"ok"`       // no reason is over the cap
	Holder   bool       `json:"holder"`   // this replica holds the reaper lease: it runs the passes
	MaxKills int        `json:"maxKills"` // the cap in force (-1: none)
	Halted   []ReapHalt `json:"halted,omitempty"`
	Message  string     `json:"message,omitempty"`
}

func (m *Mgmt) reaperStatus(ctx context.Context) ReaperStatus {
	m.mu.Lock()
	st := ReaperStatus{OK: true, Holder: m.reaper.holding, MaxKills: m.ReapMaxKills()}
	m.mu.Unlock()
	rs, ok := m.store.(reapStore)
	if !ok || st.MaxKills < 0 {
		return st
	}
	now := m.now()
	counts, err := rs.ReapCounts(ctx, now)
	if err != nil {
		st.OK, st.Message = false, "reap candidates unknown: "+err.Error()
		return st
	}
	var reasons []string
	for reason, n := range counts {
		if n > st.MaxKills {
			reasons = append(reasons, reason)
		}
	}
	sort.Strings(reasons)
	for _, reason := range reasons {
		st.Halted = append(st.Halted, ReapHalt{Reason: reason, Candidates: counts[reason], Objects: reapSample(ctx, rs, now, reason)})
	}
	if len(st.Halted) > 0 {
		st.OK, st.Message = false, reapHaltMessage(st.Halted, st.MaxKills)
	}
	return st
}

// reapHaltMessage is ReaperStatus.Message for halted reasons.
func reapHaltMessage(hs []ReapHalt, limit int) string {
	parts := make([]string, 0, len(hs))
	for _, h := range hs {
		parts = append(parts, fmt.Sprintf("%s applies to %d live objects", h.Reason, h.Candidates))
	}
	return fmt.Sprintf("reaper halted: %s, more than the %d one pass may kill for one reason, so none of them is killed. %s", strings.Join(parts, "; "), limit, ReapHaltFix)
}
