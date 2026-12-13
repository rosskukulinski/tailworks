package hostd

import (
	"time"

	"github.com/rosskukulinski/tailworks/internal/obs"
)

// Platform SLIs of the host agent (issue #901, audit finding A-06):
// tw.platform.host.*, on the host's registry next to the tenant-facing
// metrics (telemetry.go), so one scrape of GET /metrics says whether the
// host is healthy, not only what its tenants are doing.
//
//   - tw.platform.host.heartbeat_age (s): seconds since the last heartbeat
//     mgmt answered, counted from when it was sent (#501). A host fences
//     its stateful workloads once this passes FenceAfter.
//   - tw.platform.host.fenced: 1 while the host has self-fenced.
//   - tw.platform.host.restarts (counter): workerd or Node app processes
//     restarted after exiting on their own (restart.go, node.go).
//   - tw.platform.host.audit_pending: chained audit records waiting to
//     reach mgmt (audit.go).
//   - tw.platform.host.egress_refused (counter): egress refusals by
//     workload and code (egressdeny.go, #914), every one, where a
//     refused flood's audit records are rolled up.
//
// Workloads and objects by status are the existing tw.workloads and
// tw.do.objects gauges.

// platformMetrics is the telemetry's slice of the above.
type platformMetrics struct {
	restarts *obs.Counter
	started  time.Time // heartbeat age before the first heartbeat is answered

	egressRefused *obs.Counter // egressdeny.go (#914)
}

func (t *telemetry) registerPlatform() {
	r := t.reg
	t.plat.started = time.Now()
	t.plat.restarts = r.Counter("tw.platform.host.restarts", "{restart}", "Workload processes (tw.process: workerd, or the Node app) restarted after exiting on their own.",
		attrTenant, attrWorkload, "tw.process")
	r.GaugeFunc("tw.platform.host.heartbeat_age", "s", "Seconds since the last heartbeat mgmt answered (from when it was sent; since the host started while none has). Stateful workloads fence past FenceAfter.",
		nil, t.heartbeatAge)
	r.GaugeFunc("tw.platform.host.fenced", "1", "1 while this host has fenced its stateful workloads for want of a heartbeat (ADR-028 §3), else 0.",
		nil, t.fenced)
	r.GaugeFunc("tw.platform.host.audit_pending", "{record}", "Chained audit records waiting to reach mgmt (in memory and spilled to disk).",
		nil, t.auditPending)
	t.plat.egressRefused = r.Counter("tw.platform.host.egress_refused", "{refusal}", "Egress flows netd refused, by workload and code (tw.error.code); an internet_flow_limit refusal is counted here and audited once per episode.",
		attrTenant, attrWorkload, "tw.error.code")
}

func (t *telemetry) heartbeatAge(emit func(float64, ...string)) {
	t.h.mu.Lock()
	last := t.h.lastHB
	t.h.mu.Unlock()
	if last.IsZero() {
		last = t.plat.started
	}
	emit(time.Since(last).Seconds())
}

func (t *telemetry) fenced(emit func(float64, ...string)) {
	t.h.mu.Lock()
	f := t.h.fenced
	t.h.mu.Unlock()
	if f {
		emit(1)
	} else {
		emit(0)
	}
}

func (t *telemetry) auditPending(emit func(float64, ...string)) {
	if t.h.audit == nil {
		emit(0)
		return
	}
	emit(float64(t.h.audit.queued()))
}

// restarted counts a workload process that exited on its own and is being
// restarted; proc is "workerd" or "node".
func (t *telemetry) restarted(w *workload, proc string) {
	if t == nil || w == nil || t.plat.restarts == nil {
		return
	}
	t.plat.restarts.Add(1, w.tenantID, w.name, proc)
}
