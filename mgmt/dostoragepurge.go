package mgmt

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/rosskukulinski/tailworks/internal/features"
)

// Durable Object storage lifecycle (issue #834).
//
// A workload's DO storage lives on its host's disk (docs/locks.md) and an
// undeploy keeps it, so a deploy again on the same host resumes it (#577).
// Two things delete it:
//
//  1. Stale copies (staleDOStorageFor). Each host reports, now and then,
//     the DO storage it holds for workloads not assigned to it, with the
//     lease epoch it last wrote it at (do.epoch). A copy is current only
//     while the workload's lease was last held by that host and its run
//     there began at or before that epoch (leasesince.go): the run an
//     undeploy then a deploy on the same host resumes. Any other copy is
//     one #565 would discard if the workload came back, so it can never be
//     served again: mgmt says so in the reply (staleDOStorage), and the host
//     deletes it. Nothing a user can see is lost; the local copy of a
//     workload replicated to a bucket (ADR-056) is only a cache anyway.
//  2. An explicit purge (`tw undeploy --purge-storage`,
//     DELETE /v1/tenants/{id}/workloads/{workload}/storage) of a stopped
//     workload: a do_storage_purges row is queued for every host a
//     deployment of it ran on, and each deletes its DO storage (and the
//     workload's replication data in the bucket) when its heartbeat reply
//     lists it (purgeDOStorage), and reports it done (purgedDOStorage),
//     as a forget does (workloadforget.go) but keeping everything else.
//     A deploy of the workload waits until the live hosts have done it
//     (awaitDOStoragePurges), and a purge still pending once the workload
//     has been deployed again (an offline host's) is dropped instead of
//     delivered: the storage under the name is the new deployment's. That
//     offline host's old copy is then a stale copy (1) for the new run.

// WorkloadStoragePurged is DELETE /v1/tenants/{id}/workloads/{workload}/storage's answer.
type WorkloadStoragePurged struct {
	Workload string `json:"workload"`
	// Hosts are the hosts asked to delete the workload's DO storage.
	Hosts []string `json:"hosts"`
}

// doStorageCopy is a copy of a workload's DO storage on a host, recorded
// at lease epoch Epoch (heartbeat doStorage and staleDOStorage).
type doStorageCopy struct {
	TenantID string `json:"tenantID"`
	Workload string `json:"workload"`
	Epoch    int64  `json:"epoch"`
}

// PurgeWorkloadStorage queues the deletion of a stopped workload's DO
// storage on every host that ran it.
func (m *Mgmt) PurgeWorkloadStorage(ctx context.Context, tenantID, workload, reason, by string) (WorkloadStoragePurged, error) {
	res := WorkloadStoragePurged{Workload: workload, Hosts: []string{}}
	ps, ok := m.store.(doStoragePurgeStore)
	if !ok {
		return res, errf(501, "internal", "this mgmt store can't purge DO storage")
	}
	t, err := m.store.GetTenant(ctx, tenantID)
	if err != nil {
		return res, lookupErr(err, errf(404, "unknown_tenant", "tenant %q not found", tenantID))
	}
	hosts, err := ps.PurgeWorkloadStorage(ctx, t.ID, workload, m.now().UnixMilli())
	switch {
	case errors.Is(err, errWorkloadRunning):
		return res, errf(409, "workload_running", "workload %s is still running; undeploy it first (tw undeploy %s --purge-storage)", workload, workload)
	case errors.Is(err, ErrNotFound):
		return res, errf(404, "unknown_workload", "no deployment of %s for tenant %s", workload, t.ID)
	case err != nil:
		return res, asAPIError(err)
	}
	if hosts != nil {
		res.Hosts = hosts
	}
	if reason == "" {
		reason = "storage purged"
	}
	m.audit(ctx, AuditRecord{TenantID: t.ID, Kind: "workload_storage_purge", ActingFor: by},
		map[string]any{"workload": workload, "reason": reason, "by": by, "hosts": res.Hosts})
	return res, nil
}

// doStoragePurgesFor is the heartbeat's part of the explicit purge: it
// records the purges hostID reports done and returns the ones still
// pending for it. A purge of a workload deployed again since is dropped.
func (m *Mgmt) doStoragePurgesFor(ctx context.Context, hostID string, done []workloadPurge) []workloadPurge {
	ps, ok := m.store.(doStoragePurgeStore)
	if !ok {
		return nil
	}
	for _, p := range done {
		if ok, err := ps.AckDOStoragePurge(ctx, hostID, p.TenantID, p.Workload); err == nil && ok {
			m.log.Info("workload's DO storage purged from host", "host", hostID, "tenant", p.TenantID, "workload", p.Workload)
		}
	}
	rows, err := ps.DOStoragePurges(ctx, hostID)
	if err != nil {
		m.log.Warn("DO storage purges", "host", hostID, "err", err)
		return nil
	}
	var out []workloadPurge
	for _, p := range rows {
		redeployed, err := ps.DeployedSince(ctx, p.TenantID, p.Workload, p.CreatedAt)
		if err != nil {
			m.log.Warn("DO storage purges", "host", hostID, "err", err)
			return nil
		}
		if redeployed {
			ps.AckDOStoragePurge(ctx, hostID, p.TenantID, p.Workload)
			m.log.Warn("workload deployed again before this host purged its DO storage; purge dropped (the old copy is stale for the new run, and is deleted as such)",
				"host", hostID, "tenant", p.TenantID, "workload", p.Workload)
			continue
		}
		out = append(out, workloadPurge{TenantID: p.TenantID, Workload: p.Workload})
	}
	return out
}

// awaitDOStoragePurges holds a deploy of a workload whose DO storage purge
// is pending until every live host that can purge (features.DOStoragePurge)
// has done it, so the deployment can't resume the storage being deleted,
// nor a late purge delete the new deployment's. 409 storage_purging after
// workloadPurgeWait.
func (m *Mgmt) awaitDOStoragePurges(ctx context.Context, tenantID, workload string) error {
	ps, ok := m.store.(doStoragePurgeStore)
	if !ok {
		return nil
	}
	deadline := time.Now().Add(workloadPurgeWait)
	for {
		hosts, err := ps.PendingDOStoragePurges(ctx, tenantID, workload)
		if err != nil {
			return asAPIError(err)
		}
		var live []string
		for _, id := range hosts {
			if h, err := m.store.GetHost(ctx, id); err == nil && h.Live(m.now()) && slices.Contains(h.Features, features.DOStoragePurge) {
				live = append(live, id)
			}
		}
		if len(live) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return errf(409, "storage_purging",
				"workload %s's Durable Object storage is being purged and host(s) %s have not deleted it yet; retry once they have (tw host ls)",
				workload, strings.Join(live, ", "))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// staleDOStorageFor is the heartbeat's part of stale-copy cleanup: of the
// copies hostID reports, the ones that can never be served again.
func (m *Mgmt) staleDOStorageFor(ctx context.Context, hostID string, copies []doStorageCopy) []doStorageCopy {
	ps, ok := m.store.(doStoragePurgeStore)
	if !ok || len(copies) == 0 {
		return nil
	}
	names := make([]string, 0, len(copies))
	for _, c := range copies {
		names = append(names, LeaseName(c.TenantID, c.Workload))
	}
	leases, err := ps.DOStorageLeases(ctx, hostID, names)
	if err != nil {
		m.log.Warn("stale DO storage", "host", hostID, "err", err)
		return nil
	}
	var out []doStorageCopy
	for _, c := range copies {
		if l, ok := leases[LeaseName(c.TenantID, c.Workload)]; ok && doStorageCopyStale(l, hostID, c.Epoch) {
			out = append(out, c)
		}
	}
	return out
}

// doStorageCopyStale reports whether hostID's copy of a workload's DO
// storage, recorded at epoch, can never be served again: the lease was
// last held by another host, from an epoch after the copy's. Unknown
// (no since_epoch, no holder, no epoch) keeps it.
func doStorageCopyStale(l doStorageLease, hostID string, epoch int64) bool {
	last := l.LastHolder
	if last == "" {
		last = l.Holder
	}
	return last != "" && last != hostID && l.Since > 0 && epoch > 0 && l.Since > epoch
}
