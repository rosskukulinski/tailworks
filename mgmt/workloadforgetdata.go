package mgmt

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/rosskukulinski/tailworks/internal/queuecfg"
)

// Forgetting a workload's data (#840 follow-up): only the audit log
// outlives a forgotten workload. Besides its deployments and objects
// (workloadforget.go), ForgetWorkload deletes:
//
//   - its platform stores (KV, D1, R2 indexes: ADR-044), rows and journal,
//     and each one's data key, as DeleteStore does. A replica group's
//     stores are the base workload's (storeScope), so forgetting a replica
//     (`<w>--r<n>`) deletes none, and forgetting the base deletes them.
//     The R2 blobs go with the hosts' workload purge (hostd/workloadpurge_r2.go)
//     or, on a host that never ran it, with the R2 sweep, which finds them
//     unreferenced once the index is gone;
//   - its secrets (one custody entry per workload, ADR-034) and its DO
//     volume key. A secret grant is a release to the lease holder, not a
//     stored row: there is nothing else to delete;
//   - the tenant queues (ADR-039) that it declared and no other workload's
//     latest deployment declares, with their messages and data keys, as
//     DeleteQueue does. Queues are the tenant's, shared by producers and
//     consumers, so one another workload still names stays. A replica
//     declares its group's queues, so forgetting one deletes none.
//
// Custody entries go first (secrets, volume key, the data keys of the
// stores and queues read before the transaction), as for a tenant purge:
// if the transaction then fails, the forget can be run again to finish,
// and nothing is left readable in between. Keys of a store or queue
// created during the forget go after it.
//
// The workload's own replicas and previews run with its stores and
// secrets, so it isn't forgotten while one runs (409 workload_running).
// Tailnet policy entries that `tw policy --apply` added stay: tailworks
// only ever adds to the tenant's policy (RT-06), and the tags they name
// can be shared by other workloads (#850).

// forgetPrecheck refuses a forget its transaction would refuse (a live
// object, a held lease) or that would pull data from under a running
// replica or preview, before any custody entry goes. It returns the queues
// to delete with the workload.
func (m *Mgmt) forgetPrecheck(ctx context.Context, tenantID, workload string, latest []Deployment) ([]string, error) {
	if err := forgetSharedRunning(workload, latest); err != nil {
		return nil, err
	}
	live, err := m.store.ListObjects(ctx, ObjectFilter{TenantID: tenantID, Workload: workload, Status: LiveStatuses})
	if err != nil {
		return nil, asAPIError(err)
	}
	if l, err := m.store.GetLease(ctx, LeaseName(tenantID, workload)); len(live) > 0 || (err == nil && l.Holder != "" && l.ExpiresAt >= m.now().UnixMilli()) {
		return nil, errWorkloadRunningAPI(workload)
	}
	qs, err := m.forgetQueues(ctx, tenantID, workload, latest)
	if err != nil {
		return nil, asAPIError(err)
	}
	return qs, nil
}

// forgetSharedRunning refuses to forget workload while a replica or
// preview of it, which runs with its stores or secrets, still runs.
func forgetSharedRunning(workload string, latest []Deployment) error {
	for _, d := range latest {
		if d.Workload == workload || d.StoppedAt != 0 {
			continue
		}
		if replicaGroup(d.Namespaces) == workload || previewOf(d.Namespaces) == workload {
			return errf(409, "workload_running", "%s still runs with the stores and secrets of %s; undeploy it first (tw undeploy %s), then forget %s",
				d.Workload, workload, d.Workload, workload)
		}
	}
	return nil
}

// forgetQueueNames are the queues a queues config declares: produced to,
// consumed, or dead-lettered to.
func forgetQueueNames(c *queuecfg.Config) []string {
	if c == nil {
		return nil
	}
	var out []string
	for _, p := range c.Producers {
		out = append(out, p.Queue)
	}
	for _, k := range c.Consumers {
		out = append(out, k.Queue)
		if k.DeadLetterQueue != "" {
			out = append(out, k.DeadLetterQueue)
		}
	}
	return out
}

// forgetDeploymentQueues is the queues deployment id declares.
func (m *Mgmt) forgetDeploymentQueues(ctx context.Context, id string) ([]string, error) {
	if c, ok := queueDecls.Load(id); ok {
		return forgetQueueNames(c.(*queuecfg.Config)), nil
	}
	d, err := m.store.GetDeployment(ctx, id)
	if err != nil {
		return nil, err
	}
	c, err := BundleQueues(d.Bundle)
	if err != nil {
		return nil, nil // a bundle that doesn't parse declares nothing usable
	}
	queueDecls.Store(id, c)
	return forgetQueueNames(c), nil
}

// forgetQueues are the queues to delete with workload: the ones any of its
// deployments declared that no other workload's latest deployment (bar its
// own replicas) declares. None for a replica: its queues are its group's.
func (m *Mgmt) forgetQueues(ctx context.Context, tenantID, workload string, latest []Deployment) ([]string, error) {
	mine := map[string]bool{}
	for _, d := range latest {
		if d.Workload == workload && replicaGroup(d.Namespaces) != "" {
			return nil, nil
		}
	}
	ds, err := m.store.ListDeployments(ctx, DeploymentFilter{TenantID: tenantID, Workload: workload}, Page{})
	if err != nil {
		return nil, err
	}
	for _, d := range ds {
		qs, err := m.forgetDeploymentQueues(ctx, d.ID)
		if err != nil {
			return nil, err
		}
		for _, q := range qs {
			mine[q] = true
		}
	}
	if len(mine) == 0 {
		return nil, nil
	}
	for _, d := range latest {
		if d.Workload == workload || replicaGroup(d.Namespaces) == workload {
			continue
		}
		qs, err := m.forgetDeploymentQueues(ctx, d.ID)
		if err != nil {
			return nil, err
		}
		for _, q := range qs {
			delete(mine, q) // another workload still uses it
		}
	}
	out := make([]string, 0, len(mine))
	for q := range mine {
		out = append(out, q)
	}
	slices.Sort(out)
	return out, nil
}

// forgetCustody deletes the workload's secrets and volume key, and the data
// keys of incs. It returns the names of the secrets deleted.
func (m *Mgmt) forgetCustody(ctx context.Context, tenantID, workload string, incs workloadDataIncs) ([]string, error) {
	unlock, err := m.lockSecrets(ctx, tenantID, workload)
	if err != nil {
		return nil, err
	}
	set, err := m.loadSecrets(ctx, tenantID, workload)
	if err == nil {
		err = m.deleteCustodyNames(ctx, []string{secretsCustodyName(tenantID, workload)})
	}
	unlock()
	if err != nil {
		return nil, fmt.Errorf("forget %s: secrets: %w (run the forget again to finish it)", workload, err)
	}
	names := []string{volumeKeyName(tenantID, workload)}
	for _, inc := range incs.Stores {
		names = append(names, storeKeyCustodyName(tenantID, inc))
	}
	for _, inc := range incs.Queues {
		names = append(names, queueKeyCustodyName(tenantID, inc))
	}
	if err := m.deleteCustodyNames(ctx, names); err != nil {
		return nil, fmt.Errorf("forget %s: custody: %w (run the forget again to finish it)", workload, err)
	}
	secrets := make([]string, 0, len(set))
	for n := range set {
		secrets = append(secrets, n)
	}
	slices.Sort(secrets)
	return secrets, nil
}

// forgetCustodyAfter deletes the data keys of stores and queues the
// transaction removed that weren't in pre (created during the forget), and
// drops every removed one's cached key.
func (m *Mgmt) forgetCustodyAfter(ctx context.Context, tenantID string, pre, got workloadDataIncs) {
	var late []string
	for _, inc := range got.Stores {
		storeKeys.Delete(inc)
		if !slices.Contains(pre.Stores, inc) {
			late = append(late, storeKeyCustodyName(tenantID, inc))
		}
	}
	for _, inc := range got.Queues {
		queueKeys.Delete(inc)
		if !slices.Contains(pre.Queues, inc) {
			late = append(late, queueKeyCustodyName(tenantID, inc))
		}
	}
	if err := m.deleteCustodyNames(ctx, late); err != nil {
		m.log.Warn("workload forgotten, but data keys of stores created during the forget are still in custody", "tenant", tenantID, "n", len(late), "err", err)
	}
}

// forgetAuditData records each store, queue and secret the forget deleted,
// under the kinds their own deletes use, with reason "workload forgotten".
func (m *Mgmt) forgetAuditData(ctx context.Context, tenantID, workload, by string, gone workloadForgotten, secrets []string) {
	for _, s := range gone.Stores {
		kind, name, _ := strings.Cut(s, "/")
		m.audit(ctx, AuditRecord{TenantID: tenantID, Kind: "store_delete", ActingFor: by},
			map[string]any{"workload": workload, "kind": kind, "name": name, "by": by, "reason": "workload forgotten"})
	}
	for _, q := range gone.Queues {
		m.audit(ctx, AuditRecord{TenantID: tenantID, Kind: "queue_delete", ActingFor: by},
			map[string]any{"queue": q, "workload": workload, "by": by, "reason": "workload forgotten"})
	}
	for _, n := range secrets {
		m.audit(ctx, AuditRecord{TenantID: tenantID, Kind: "secret_delete", ActingFor: by},
			map[string]any{"workload": workload, "name": n, "by": by, "reason": "workload forgotten"})
	}
}
