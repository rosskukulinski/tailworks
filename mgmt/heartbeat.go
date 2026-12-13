package mgmt

import (
	"context"
	"time"
)

// The heartbeat's batched store calls (issue #898, audit finding A-03):
// one statement for a host's deployment statuses, one for its lease
// renewals, and the assignments version that lets an unchanged host skip
// GET /v1/hosts/{id}/assignments. ReportHostStatus (service.go) calls
// these; the store methods are in sqlstore_assignments.go.

// setDepStatuses records a heartbeat's deployment statuses: setDepStatus
// for each (one store statement for all of them, on a detached context
// as setDepStatus uses), then what each status carries besides.
func (m *Mgmt) setDepStatuses(ctx context.Context, hostID string, sts []DeploymentStatus) {
	reported := make([]DeploymentStatus, 0, len(sts))
	for _, d := range sts {
		if d.DeploymentID != "" {
			reported = append(reported, d)
		}
	}
	if len(reported) == 0 {
		return
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.store.SetDeploymentStatuses(sctx, hostID, reported, m.now().UnixMilli()); err != nil {
		m.log.Warn("deployment statuses", "host", hostID, "err", err)
	}
	for _, d := range reported {
		m.recordCronLast(ctx, hostID, d) // cronlast.go (#600)
		m.recordDOReplication(ctx, hostID, d)
	}
}

// renewLeases renews the leases a heartbeat reports, in one statement,
// and returns the entries the host no longer holds (its reply's revoke):
// as with one RenewLease per lease, an entry whose renew fails for any
// reason is revoked.
func (m *Mgmt) renewLeases(ctx context.Context, hostID string, leases []HeartbeatLease, now time.Time) []string {
	revoke := []string{}
	if len(leases) == 0 {
		return revoke
	}
	rs := make([]LeaseRenewal, len(leases))
	for i, hl := range leases {
		rs[i] = LeaseRenewal{Name: m.resolveLease(ctx, hostID, hl.Namespace), Epoch: hl.Epoch}
	}
	renewed, err := m.store.RenewLeases(ctx, hostID, rs, NamespaceLeaseTTL, now)
	if err != nil {
		m.log.Warn("lease renew", "host", hostID, "leases", len(rs), "err", err)
	}
	held := make(map[LeaseRenewal]bool, len(renewed))
	for _, l := range renewed {
		held[LeaseRenewal{Name: l.Name, Epoch: l.Epoch}] = true
	}
	for i, hl := range leases {
		if err != nil || !held[rs[i]] {
			revoke = append(revoke, hl.Namespace)
		}
	}
	return revoke
}

// assignmentsVersion is the heartbeat reply's assignmentsVersion: "" when
// the store can't say, so the host lists its assignments as it always did.
func (m *Mgmt) assignmentsVersion(ctx context.Context, hostID string) string {
	v, err := m.store.AssignmentsVersion(ctx, hostID)
	if err != nil {
		m.log.Warn("assignments version", "host", hostID, "err", err)
		return ""
	}
	return v
}
