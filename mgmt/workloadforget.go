package mgmt

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/rosskukulinski/tailworks/internal/features"
)

// Forgetting a workload (issue #840): `tw undeploy <w> --forget`,
// DELETE /v1/tenants/{id}/workloads/{workload}.
//
// An undeploy stops a workload and keeps its records. Forgetting a stopped
// workload removes what is left of it:
//
//  1. its killed and failed objects, as a deploy after an undeploy does
//     (redeploy.go): pending device deletes first, then the rows and their
//     kill revocations, each audited "purge" with reason "workload
//     forgotten", so every name it had can be created again;
//  2. in one transaction (ForgetWorkload), those rows, every deployment
//     record, and the rows that only mean something with a deployment
//     (cron last-run, exposure, its public-name claim); a workload_purges
//     row is queued for every host a deployment ran on;
//  3. each such host deletes tenants/<tenant>/workloads/<workload>/ (its
//     Durable Object storage) and the workload's DO replication data in
//     the bucket when its heartbeat reply lists the workload
//     (purgeWorkloads), and reports it done (purgedWorkloads). A host
//     that is offline gets it when it comes back.
//
// Its stores, queues it alone declared, secrets and volume key go too
// (workloadforgetdata.go): only the audit chain stays. The lease row stays
// (released), so lease epochs stay monotonic.
//
// A purge must never reach data of a new deployment under the same name.
// So a deploy of the name waits (briefly) until the live hosts with a
// purge pending have done it (awaitWorkloadPurges), and once the workload
// has a deployment again, a purge still pending (an offline host's) is
// dropped instead of delivered (workloadPurgesFor).

// WorkloadForgotten is DELETE /v1/tenants/{id}/workloads/{workload}'s answer.
type WorkloadForgotten struct {
	Workload    string `json:"workload"`
	Deployments int64  `json:"deployments"`
	Objects     int64  `json:"objects"`
	// Stores, Queues and Secrets count the platform stores, tenant queues
	// and secrets deleted with it (workloadforgetdata.go).
	Stores  int64 `json:"stores"`
	Queues  int64 `json:"queues"`
	Secrets int64 `json:"secrets"`
	// Hosts are the hosts asked to delete the workload's local state.
	Hosts []string `json:"hosts"`

	// PolicyRemoved and PolicyNotRemoved: the tailnet policy entries
	// removed with it, and why any tailworks wrote stay (forgetpolicy.go).
	PolicyRemoved    string `json:"policyRemoved,omitempty"`
	PolicyNotRemoved string `json:"policyNotRemoved,omitempty"`
}

// workloadPurgeWait bounds how long a deploy waits for live hosts to purge
// a forgotten workload of the same name.
const workloadPurgeWait = 2 * HostLeaseTTL

// ForgetWorkload removes a stopped workload's deployment history and dead
// objects, and queues the deletion of its DO storage on every host that
// ran it.
func (m *Mgmt) ForgetWorkload(ctx context.Context, tenantID, workload, reason, by string, po forgetPolicyOpts) (WorkloadForgotten, error) {
	res := WorkloadForgotten{Workload: workload, Hosts: []string{}}
	fs, ok := m.store.(workloadForgetStore)
	if !ok {
		return res, errf(501, "internal", "this mgmt store can't forget workloads")
	}
	t, err := m.store.GetTenant(ctx, tenantID)
	if err != nil {
		return res, lookupErr(err, errf(404, "unknown_tenant", "tenant %q not found", tenantID))
	}
	latest, err := m.store.LatestDeployments(ctx, t.ID)
	if err != nil {
		return res, asAPIError(err)
	}
	found := false
	need := newForgetPolicyNeeds()
	for _, d := range latest {
		if d.Workload != workload {
			continue
		}
		found = true
		if n, err := m.forgetPolicyNeedsOf(ctx, t, d); err == nil { // forgetpolicy.go
			need = n
		}
		if d.StoppedAt == 0 {
			return res, errWorkloadRunningAPI(workload)
		}
	}
	if !found {
		return res, errf(404, "unknown_workload", "no deployment of %s for tenant %s", workload, t.ID)
	}
	ds, ok := m.store.(workloadDataStore)
	if !ok {
		return res, errf(501, "internal", "this mgmt store can't forget workloads")
	}
	queues, err := m.forgetPrecheck(ctx, t.ID, workload, latest) // workloadforgetdata.go
	if err != nil {
		return res, err
	}
	if reason == "" {
		reason = "forgotten"
	}
	dead, err := m.store.ListObjects(ctx, ObjectFilter{TenantID: t.ID, Workload: workload, Status: []string{StatusKilled, StatusFailed}})
	if err != nil {
		return res, asAPIError(err)
	}
	m.deleteDeadDevices(ctx, dead, "forget") // redeploy.go
	incs, err := ds.WorkloadDataIncs(ctx, t.ID, workload, queues)
	if err != nil {
		return res, asAPIError(err)
	}
	secrets, err := m.forgetCustody(ctx, t.ID, workload, incs) // secrets, volume key, data keys: first
	if err != nil {
		return res, err
	}
	byID := map[string]Object{}
	ids := make([]string, 0, len(dead))
	for _, o := range dead {
		byID[o.ID] = o
		ids = append(ids, o.ID)
	}
	l := m.tenantLock(t.ID)
	l.Lock()
	gone, err := fs.ForgetWorkload(ctx, workloadForget{TenantID: t.ID, Workload: workload, Objects: ids,
		PublicTailnet: publicTailnet(t), PublicName: t.Name(workload), Now: m.now().UnixMilli(),
		Queues: queues})
	l.Unlock()
	switch {
	case errors.Is(err, errWorkloadRunning):
		return res, errWorkloadRunningAPI(workload)
	case errors.Is(err, ErrNotFound):
		return res, errf(404, "unknown_workload", "no deployment of %s for tenant %s", workload, t.ID)
	case err != nil:
		return res, asAPIError(err)
	}
	for _, id := range gone.Objects {
		o := byID[id]
		m.mu.Lock()
		delete(m.waiters, id)
		m.mu.Unlock()
		m.audit(ctx, AuditRecord{TenantID: t.ID, ObjectID: id, Kind: "purge", ActingFor: by},
			map[string]any{"workload": workload, "namespace": o.Namespace, "name": o.Name, "status": o.Status, "reason": "workload forgotten"})
	}
	m.forgetCustodyAfter(ctx, t.ID, incs, gone.Data)
	m.forgetAuditData(ctx, t.ID, workload, by, gone, secrets)
	if len(secrets) > 0 {
		gone.Counts["secrets"] = int64(len(secrets))
	}
	res.Deployments = gone.Counts["deployments"]
	res.Objects = gone.Counts["objects"]
	res.Stores = gone.Counts["stores"]
	res.Queues = gone.Counts["queues"]
	res.Secrets = gone.Counts["secrets"]
	if gone.Hosts != nil {
		res.Hosts = gone.Hosts
	}
	m.audit(ctx, AuditRecord{TenantID: t.ID, Kind: "workload_forget", ActingFor: by}, map[string]any{"workload": workload,
		"reason": reason, "by": by, "deployments": res.Deployments, "objects": res.Objects, "stores": res.Stores, "queues": res.Queues,
		"secrets": res.Secrets, "hosts": res.Hosts, "removed": gone.Counts})
	res.PolicyRemoved, res.PolicyNotRemoved = m.forgetPolicy(ctx, t, workload, need, po, by)
	return res, nil
}

func errWorkloadRunningAPI(workload string) *Error {
	return errf(409, "workload_running", "workload %s is still running; undeploy it first (tw undeploy %s), then forget it", workload, workload)
}

// workloadPurgesFor is the heartbeat's part: it records the purges hostID
// reports done and returns the ones still pending for it. A pending purge
// of a workload that has been deployed again is dropped, not delivered: the
// data under its name is the new deployment's now.
func (m *Mgmt) workloadPurgesFor(ctx context.Context, hostID string, done []workloadPurge) []workloadPurge {
	fs, ok := m.store.(workloadForgetStore)
	if !ok {
		return nil
	}
	for _, p := range done {
		if ok, err := fs.AckWorkloadPurge(ctx, hostID, p.TenantID, p.Workload); err == nil && ok {
			m.log.Info("forgotten workload purged from host", "host", hostID, "tenant", p.TenantID, "workload", p.Workload)
		}
	}
	ps, err := fs.WorkloadPurges(ctx, hostID)
	if err != nil {
		m.log.Warn("workload purges", "host", hostID, "err", err)
		return nil
	}
	var out []workloadPurge
	for _, p := range ps {
		redeployed, err := fs.HasDeployments(ctx, p.TenantID, p.Workload)
		if err != nil {
			m.log.Warn("workload purges", "host", hostID, "err", err)
			return nil
		}
		if redeployed {
			fs.AckWorkloadPurge(ctx, hostID, p.TenantID, p.Workload)
			m.log.Warn("forgotten workload deployed again before this host purged it; purge dropped (the host discards the old DO storage when the workload moves there, docs/locks.md)",
				"host", hostID, "tenant", p.TenantID, "workload", p.Workload)
			continue
		}
		out = append(out, p)
	}
	return out
}

// awaitWorkloadPurges holds a deploy of a forgotten workload's name until
// every live host with a purge of it pending has done it (it gets the purge
// at its next heartbeat), so the new deployment can't start on the old DO
// storage, nor a late purge delete the new one's. 409 workload_purging
// after workloadPurgeWait. Hosts that aren't live don't hold it up, nor
// do hosts too old to purge (no features.WorkloadPurge): they ignore the
// purge until they are upgraded.
func (m *Mgmt) awaitWorkloadPurges(ctx context.Context, tenantID, workload string) error {
	fs, ok := m.store.(workloadForgetStore)
	if !ok {
		return nil
	}
	deadline := time.Now().Add(workloadPurgeWait)
	for {
		hosts, err := fs.PendingWorkloadPurges(ctx, tenantID, workload)
		if err != nil {
			return asAPIError(err)
		}
		var live []string
		for _, id := range hosts {
			if h, err := m.store.GetHost(ctx, id); err == nil && h.Live(m.now()) && slices.Contains(h.Features, features.WorkloadPurge) {
				live = append(live, id)
			}
		}
		if len(live) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return errf(409, "workload_purging",
				"workload %s was forgotten and host(s) %s have not deleted its old Durable Object storage yet; retry once they have (tw host ls)",
				workload, strings.Join(live, ", "))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}
