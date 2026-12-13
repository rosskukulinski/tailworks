package mgmt

import (
	"context"
	"errors"
	"strings"
	"time"
)

// HeartbeatLease is one lease a host believes it holds.
type HeartbeatLease struct {
	Namespace string `json:"namespace"`
	Epoch     int64  `json:"epoch"`
}

// HeartbeatResponse is the heartbeat reply. RevokeObjects is an addition to
// the v0 contract: object IDs killed in the last RevocationWindow that this
// host must kill (idempotent; repeated until the window passes).
type HeartbeatResponse struct {
	OK            bool     `json:"ok"`
	Revoke        []string `json:"revoke"`
	RevokeObjects []string `json:"revokeObjects"`

	// PurgeTenants are deleted tenants whose local state this host must
	// remove (tenantpurge.go); listed until the host reports them done.
	PurgeTenants []string `json:"purgeTenants,omitempty"`

	// PurgeWorkloads are forgotten workloads whose local state this host
	// must remove (workloadforget.go); listed until the host reports them.
	PurgeWorkloads []workloadPurge `json:"purgeWorkloads,omitempty"`

	// PurgeDOStorage are workloads whose DO storage this host must delete
	// (dostoragepurge.go); listed until the host reports them done.
	PurgeDOStorage []workloadPurge `json:"purgeDOStorage,omitempty"`

	// StaleDOStorage are the reported DO storage copies that can never be
	// served again (dostoragepurge.go): the host deletes them.
	StaleDOStorage []doStorageCopy `json:"staleDOStorage,omitempty"`

	// AssignmentsVersion identifies the host's assignments (#898,
	// heartbeat.go): a host that listed them at this version has nothing
	// new to list (hostd/assignsync.go). Opaque; "" when unknown.
	AssignmentsVersion string `json:"assignmentsVersion,omitempty"`
}

func (m *Mgmt) Heartbeat(ctx context.Context, hostID string, liveNodes int, leases []HeartbeatLease, deps ...DeploymentStatus) (HeartbeatResponse, error) {
	return m.ReportHostStatus(ctx, hostID, HostReport{LiveNodes: liveNodes, Leases: leases, Deployments: deps})
}

// HostReport is the heartbeat body (PUT /v1/hosts/{id}/status).
type HostReport struct {
	LiveNodes   int                `json:"liveNodes"`
	Leases      []HeartbeatLease   `json:"leases"`
	Deployments []DeploymentStatus `json:"deployments"`

	// Workloads is the host's active deployments (#837); nil (a hostd
	// from before it reported them) counts the live Deployments.
	Workloads *int `json:"workloads"`
	// Usage is the live capacity usage (nil: not reported). Containers are
	// the running containers; nil (not reported) skips the reconciliation,
	// an empty list means none run.
	Usage      *HostUsage         `json:"usage"`
	Containers []RunningContainer `json:"containers"`

	// PurgedTenants are the deleted tenants whose local state this host
	// removed (the heartbeat reply's PurgeTenants; tenantpurge.go).
	PurgedTenants []string `json:"purgedTenants"`

	// PurgedWorkloads are the forgotten workloads whose local state this
	// host removed (the heartbeat reply's PurgeWorkloads; workloadforget.go).
	PurgedWorkloads []workloadPurge `json:"purgedWorkloads"`

	// PurgedDOStorage are the workloads whose DO storage this host deleted
	// (the heartbeat reply's PurgeDOStorage; dostoragepurge.go).
	PurgedDOStorage []workloadPurge `json:"purgedDOStorage"`

	// DOStorage are this host's copies of DO storage of workloads not
	// assigned to it (dostoragepurge.go); nil: not reported this time.
	DOStorage []doStorageCopy `json:"doStorage"`
}

// ReportHostStatus is a heartbeat: host liveness and usage, lease renewals,
// deployment statuses and the container reservation reconciliation.
func (m *Mgmt) ReportHostStatus(ctx context.Context, hostID string, rep HostReport) (HeartbeatResponse, error) {
	liveNodes, leases := rep.LiveNodes, rep.Leases
	m.setDepStatuses(ctx, hostID, rep.Deployments) // heartbeat.go (#898): one statement
	now := m.now()
	if err := m.store.TouchHost(ctx, hostID, liveNodes, rep.workloads(), rep.Usage, now); err != nil {
		if errors.Is(err, ErrNotFound) {
			return HeartbeatResponse{}, errf(404, "host_not_registered", "host %s is not registered", hostID)
		}
		return HeartbeatResponse{}, err
	}
	resp := HeartbeatResponse{OK: true, Revoke: []string{}, RevokeObjects: []string{}}
	resp.Revoke = m.renewLeases(ctx, hostID, leases, now) // heartbeat.go (#898): one statement
	if rep.Containers != nil {
		m.reconcileContainers(ctx, hostID, rep.Containers)
	}
	objs, err := m.store.Revocations(ctx, hostID, now.Add(-m.cfg.RevocationWindow))
	if err != nil {
		return resp, err
	}
	resp.RevokeObjects = append(resp.RevokeObjects, objs...)
	resp.PurgeTenants = m.tenantPurgesFor(ctx, hostID, rep.PurgedTenants) // tenantpurge.go

	resp.PurgeWorkloads = m.workloadPurgesFor(ctx, hostID, rep.PurgedWorkloads) // workloadforget.go

	resp.PurgeDOStorage = m.doStoragePurgesFor(ctx, hostID, rep.PurgedDOStorage) // dostoragepurge.go (#834)
	resp.StaleDOStorage = m.staleDOStorageFor(ctx, hostID, rep.DOStorage)
	resp.AssignmentsVersion = m.assignmentsVersion(ctx, hostID) // heartbeat.go (#898)
	return resp, nil
}

// resolveLease maps a heartbeat "namespace" to a lease name. Accepted forms:
// the lease name itself ("<tenant>/<workload>"), a workload name, or a DO
// class name of a deployment assigned to this host.
func (m *Mgmt) resolveLease(ctx context.Context, hostID, ns string) string {
	if strings.Contains(ns, "/") {
		return ns
	}
	as, _ := m.store.Assignments(ctx, hostID)
	for _, d := range as {
		if d.Workload == ns {
			return LeaseName(d.TenantID, d.Workload)
		}
		for _, c := range d.Namespaces {
			if c.Class == ns {
				return LeaseName(d.TenantID, d.Workload)
			}
		}
	}
	return ns
}

// The heartbeat's batched store calls (issue #898, audit finding A-03):
// one statement for a host's deployment statuses, one for its lease
// renewals, and the assignments version that lets an unchanged host skip
// GET /v1/hosts/{id}/assignments. ReportHostStatus (above) calls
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
