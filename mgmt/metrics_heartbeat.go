package mgmt

import (
	"time"

	"github.com/rosskukulinski/tailworks/internal/obs"
)

// Assignment listings (issue #898), next to the heartbeat SLIs in
// metrics_sli.go. A host lists its assignments (GET /v1/hosts/{id}/
// assignments) when the heartbeat's assignmentsVersion changed, every
// AssignmentsRefreshTicks heartbeats otherwise, and when a push or a
// failed heartbeat asks: at the default heartbeat, a steady fleet lists
// about hosts ÷ 10 times a second. A listing rate near the heartbeat
// rate (tw.platform.heartbeats) means the version keeps changing (deploy
// churn, leases flapping) or hosts from before the version are polling.
var listSLI = newListMetrics(metrics.reg)

type listMetrics struct {
	lists   *obs.Counter   // tw.platform.assignments.lists
	listDur *obs.Histogram // tw.platform.assignments.list.duration
}

func newListMetrics(r *obs.Registry) *listMetrics {
	return &listMetrics{
		lists: r.Counter("tw.platform.assignments.lists", "{listing}", "Assignment listings by hosts (GET /v1/hosts/{id}/assignments): a host lists when its heartbeat's assignmentsVersion changed, every 10 heartbeats otherwise."),
		listDur: r.Histogram("tw.platform.assignments.list.duration", "s", "One assignment listing, from the request's arrival to its answer (one join, then one read per tenant).",
			obs.DurationBuckets),
	}
}

// observeList records one listing (v1.go ListHostAssignments).
func (l *listMetrics) observeList(d time.Duration) {
	l.lists.Add(1)
	l.listDur.Observe(d.Seconds())
}
