package mgmt

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rosskukulinski/tailworks/internal/obs"
)

// Platform SLIs (issue #901, audit finding A-06): what mgmt itself is
// doing, next to the mint histograms in metrics.go, on the same
// per-process registry (GET /metrics). Everything is tw.platform.*; the
// Prometheus translation gives counters a _total suffix and durations a
// _seconds one, so alert rules read naturally (#903).
//
// Nothing here adds a store scan: hosts are read at the scrape (one small
// table, as GET /v1/status reads it); objects by status are one aggregate
// over the objects status index on every reaper tick (reaper.go
// sampleLiveObjects); the clock, replica and device delete gauges are
// in-memory reads. Counters and histograms are fed from
// the paths they measure (the heartbeat handler, writeErr, the audit
// outbox, the reaper) and from the store driver (sqlstore_metrics.go).
var sli = newSLIMetrics(metrics.reg)

// StoreOpBuckets cover one store statement, from a SQLite point read
// (well under 1 ms) to a Postgres round trip under contention (seconds).
var StoreOpBuckets = []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

type sliMetrics struct {
	heartbeats    *obs.Counter   // tw.platform.heartbeats{tw.heartbeat.outcome}
	heartbeatDur  *obs.Histogram // tw.platform.heartbeat.duration
	renewFailures *obs.Counter   // tw.platform.lease.renew_failures
	storeDur      *obs.Histogram // tw.platform.store.op.duration{tw.store.op, tw.store.table}
	storeErrors   *obs.Counter   // tw.platform.store.errors{tw.store.op, tw.store.table}
	auditAppended *obs.Counter   // tw.platform.audit.appended
	auditDrainErr *obs.Counter   // tw.platform.audit.drain_failures
	reaperKills   *obs.Counter   // tw.platform.reaper.kills{tw.kill.reason}
	apiErrors     *obs.Counter   // tw.platform.api.errors{http.response.status_code, tw.error.code}

	// mintUnknown counts mint commits whose outcome could not be read back
	// within the mint's budget, by how the reconcile settled them (mintundo.go).
	mintUnknown *obs.Counter // tw.platform.mint.unknown{tw.mint.resolution}

	// cur is the Mgmt the gauges read: the one Start ran (one per
	// process; tests start many, the newest wins).
	cur atomic.Pointer[Mgmt]

	// auditOutbox is how many intents older than the drain delay the last
	// outbox drain found (auditoutbox.go).
	auditOutbox atomic.Int64

	mu      sync.Mutex
	objects map[string]int // live objects by status, from the last reaper tick (nil: none yet)
}

func newSLIMetrics(r *obs.Registry) *sliMetrics {
	s := &sliMetrics{
		heartbeats: r.Counter("tw.platform.heartbeats", "{heartbeat}", "Host heartbeats (PUT /v1/hosts/{id}/status) by outcome.",
			"tw.heartbeat.outcome"),
		heartbeatDur: r.Histogram("tw.platform.heartbeat.duration", "s", "One host heartbeat, from the request's arrival to its answer (all its store statements).",
			obs.DurationBuckets),
		renewFailures: r.Counter("tw.platform.lease.renew_failures", "{lease}", "Namespace leases a heartbeat could not renew (the host is told to revoke them)."),
		storeDur: r.Histogram("tw.platform.store.op.duration", "s", "One store statement at the driver, by verb and table (begin/commit/rollback, ping and prepare have no table).",
			StoreOpBuckets, "tw.store.op", "tw.store.table"),
		storeErrors: r.Counter("tw.platform.store.errors", "{statement}", "Store statements the driver failed (connection, SQLITE_BUSY, constraint, cancelled context), by verb and table.",
			"tw.store.op", "tw.store.table"),
		auditAppended: r.Counter("tw.platform.audit.appended", "{record}", "Audit records this replica appended to the hash chain (from the outbox)."),
		auditDrainErr: r.Counter("tw.platform.audit.drain_failures", "{attempt}", "Audit outbox intents whose append to the chain failed (kept in the outbox; retried by the next drain)."),
		reaperKills: r.Counter("tw.platform.reaper.kills", "{object}", "Objects the reaper killed, by reason (ttl_expired, parent_dead, pool_unjoined; cascades count every object).",
			"tw.kill.reason"),
		apiErrors: r.Counter("tw.platform.api.errors", "{response}", "Error responses of the mgmt API by status and error code (docs/errors.md), on every listener; the certificate lookup's no_cert is an expected answer and not counted.",
			"http.response.status_code", "tw.error.code"),
		mintUnknown: r.Counter("tw.platform.mint.unknown", "{attempt}", "Mint commits whose outcome (landed or not) the store could not tell within the mint's budget, by how the later reconcile settled them: kept (the commit had landed), undone (it had not: the attempt's key and custody entry were deleted), unresolved (the store stayed unreadable; the key expires at the API).",
			"tw.mint.resolution"),
	}
	r.GaugeFunc("tw.platform.hosts", "{host}", "Registered hosts by status: live (heartbeated within the host lease TTL), stale (not), pending (added, never registered).",
		[]string{"tw.host.status"}, s.hosts)
	r.GaugeFunc("tw.platform.objects", "{object}", "Live objects by status (pending, minted, assigned, ready), counted on the last reaper tick.",
		[]string{"tw.object.status"}, s.liveObjects)
	r.GaugeFunc("tw.platform.audit.outbox", "{intent}", "Audit intents older than the drain delay that the last outbox drain found (0: every state change's record reached the chain).",
		nil, func(emit func(float64, ...string)) { emit(float64(s.auditOutbox.Load())) })
	r.GaugeFunc("tw.platform.device_deletes.pending", "{device}", "Killed objects whose tailnet device this replica still has to delete.",
		nil, s.pendingDeletes)
	r.GaugeFunc("tw.platform.clock.offset", "s", "Store clock minus this replica's wall clock at the last sync (0 with SQLite: the local clock is the store clock).",
		nil, s.clockOffset)
	r.GaugeFunc("tw.platform.clock.sync_age", "s", "Seconds since the store clock was last sampled (0 with SQLite).",
		nil, s.clockSyncAge)
	r.GaugeFunc("tw.platform.clock.ok", "1", "1 while this replica's clock agrees with the store clock within MaxClockOffset and was sampled within MaxClockSyncAge (GET /v1/status clock.ok), else 0.",
		nil, s.clockOK)
	r.GaugeFunc("tw.platform.replicas.live", "{replica}", "tw-mgmt replicas seen on this store within ReplicaLiveTTL, this one included.",
		nil, s.replicasLive)
	r.GaugeFunc("tw.platform.replicas.ok", "1", "1 while the live replicas agree on custody and versions (GET /v1/status replicas.ok), else 0.",
		nil, s.replicasOK)
	return s
}

// attach makes m the Mgmt the gauges read (Start).
func (s *sliMetrics) attach(m *Mgmt) { s.cur.Store(m) }

// observeHeartbeat records one heartbeat (v1.go ReportHostStatus): its
// duration and outcome, and the leases it could not renew.
func (s *sliMetrics) observeHeartbeat(d time.Duration, resp HeartbeatResponse, err error) {
	outcome := "ok"
	if err != nil {
		outcome = "error"
	}
	s.heartbeats.Add(1, outcome)
	s.heartbeatDur.Observe(d.Seconds())
	if n := len(resp.Revoke); n > 0 {
		s.renewFailures.Add(float64(n))
	}
}

// storeOp records one store statement (sqlstore_metrics.go).
func (s *sliMetrics) storeOp(op, table string, start time.Time, err error) {
	s.storeDur.Observe(time.Since(start).Seconds(), op, table)
	if err != nil {
		s.storeErrors.Add(1, op, table)
	}
}

// auditDrained records one attempt to append an outbox intent to the
// chain (auditoutbox.go): appended is DrainAuditIntent's result.
func (s *sliMetrics) auditDrained(appended bool, err error) {
	switch {
	case err != nil:
		s.auditDrainErr.Add(1)
	case appended:
		s.auditAppended.Add(1)
	}
}

// reaperKilled records a reaper kill of n objects (reaper.go Reap).
func (s *sliMetrics) reaperKilled(reason string, n int) {
	if n > 0 {
		s.reaperKills.Add(float64(n), reason)
	}
}

// apiError records one error response (server.go writeErr). An expected
// answer that is an error only in form is not counted: no_cert, the
// certificate lookup's "not a tailworks object" (obo.go NodeCert), which
// hostd asks for every caller that isn't an object (#1039).
func (s *sliMetrics) apiError(status int, code string) {
	if code == "no_cert" {
		return
	}
	s.apiErrors.Add(1, strconv.Itoa(status), code)
}

// observeLiveObjects samples the objects by status (CountObjects, on every
// reaper tick: reaper.go sampleLiveObjects). Every live status gets a
// series, so a status with no objects reads 0 rather than disappearing;
// the dead statuses are not reported.
func (s *sliMetrics) observeLiveObjects(counts map[string]int) {
	n := make(map[string]int, len(LiveStatuses))
	for _, st := range LiveStatuses {
		n[st] = counts[st]
	}
	s.mu.Lock()
	s.objects = n
	s.mu.Unlock()
}

func (s *sliMetrics) liveObjects(emit func(float64, ...string)) {
	s.mu.Lock()
	n := s.objects
	s.mu.Unlock()
	if n == nil {
		return // no reaper tick yet
	}
	for _, st := range LiveStatuses {
		emit(float64(n[st]), st)
	}
}

// hostsByStatus counts the registered hosts as GET /v1/hosts reports them
// (pending, live, stale). It reads the hosts table: one row per host.
func (m *Mgmt) hostsByStatus(ctx context.Context) (map[string]int, error) {
	hosts, err := m.store.ListHosts(ctx, Page{})
	if err != nil {
		return nil, err
	}
	now := m.now()
	n := map[string]int{"live": 0, "stale": 0, "pending": 0}
	for _, h := range hosts {
		switch {
		case h.Pending():
			n["pending"]++
		case h.Live(now):
			n["live"]++
		default:
			n["stale"]++
		}
	}
	return n, nil
}

// scrapeTimeout bounds the store read a scrape makes.
const scrapeTimeout = 2 * time.Second

func (s *sliMetrics) hosts(emit func(float64, ...string)) {
	m := s.cur.Load()
	if m == nil || m.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(m.ctx, scrapeTimeout)
	defer cancel()
	n, err := m.hostsByStatus(ctx)
	if err != nil {
		return // the store is the problem; tw.platform.store.errors says so
	}
	for _, st := range []string{"live", "stale", "pending"} {
		emit(float64(n[st]), st)
	}
}

func (s *sliMetrics) pendingDeletes(emit func(float64, ...string)) {
	if m := s.cur.Load(); m != nil {
		emit(float64(m.PendingDeletes()))
	}
}

func (s *sliMetrics) clockOffset(emit func(float64, ...string)) {
	if m := s.cur.Load(); m != nil {
		emit(float64(m.clockStatus().OffsetMs) / 1000)
	}
}

func (s *sliMetrics) clockSyncAge(emit func(float64, ...string)) {
	if m := s.cur.Load(); m != nil {
		emit(float64(m.clockStatus().SyncAgeMs) / 1000)
	}
}

func (s *sliMetrics) clockOK(emit func(float64, ...string)) {
	if m := s.cur.Load(); m != nil {
		emit(boolGauge(m.clockStatus().OK))
	}
}

func (s *sliMetrics) replicasLive(emit func(float64, ...string)) {
	if m := s.cur.Load(); m != nil {
		emit(float64(m.replicaStatus().Live))
	}
}

func (s *sliMetrics) replicasOK(emit func(float64, ...string)) {
	if m := s.cur.Load(); m != nil {
		emit(boolGauge(m.replicaStatus().OK))
	}
}

func boolGauge(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
