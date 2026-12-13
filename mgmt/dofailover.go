package mgmt

import (
	"context"
	"slices"
	"time"

	"github.com/rosskukulinski/tailworks/internal/features"
)

// Moving and failing over workloads whose Durable Objects are replicated
// to a bucket (ADR-056 phase 3, issue #542, docs/do-replication.md).
//
// Without a bucket a stateful workload's DO storage is on its host's disk,
// so ADR-028 §3 guards every move: off a silent host it needs
// --force-takeover, off a live one --replace --force-takeover, and a drain
// needs --allow-local-state-loss. With a bucket the storage follows the
// workload: every acknowledged write is in the bucket, and workerd restores
// each object from it wherever the workload runs next. So those moves need
// no confirmation when both hold:
//
//   - the workload's current deployment last reported its DO storage as
//     replicated (or bucket_unreachable: its acknowledged writes are in the
//     bucket all the same), and
//   - the new host replicates to the same bucket, prefix and endpoint: it
//     advertises the old host's "do-bucket:<fingerprint>" feature
//     (internal/features, hostd/dobucket Fingerprint).
//
// Placement requires that feature for such a workload (doBucketNeed), so a
// move goes to a host where the objects restore rather than start empty.
//
// The failover pass (doFailoverOnce) moves such workloads off a host that
// stopped heartbeating, once the workload's lease has expired. By then the
// host has fenced itself (ADR-028: FenceAfter < NamespaceLeaseTTL) and its
// workerd has handed its objects back to the bucket, or, if the host died,
// workerd's node lease in the bucket runs out. The bucket's ownership
// epoch, not mgmt, is what keeps two processes from acknowledging writes
// to one object. Workloads that aren't replicated keep the guarded path.

// DefaultDOFailoverInterval is how often a mgmt replica looks for
// replicated workloads to move off silent hosts (Config.DOFailoverInterval).
// It only bounds how soon after a lease expires the move starts; no other
// timing depends on it (ADR-028, "Timing relations").
const DefaultDOFailoverInterval = 5 * time.Second

// doFailoverRetry is how long a workload whose failover failed (no host
// with its bucket, say) waits before the next try.
const doFailoverRetry = time.Minute

// doFailoverBy is the deployer the failover's deploys are audited under.
const doFailoverBy = "tw-failover"

// replicatedFeature is the do-bucket feature of d's host when d last
// reported its DO storage in that bucket ("" otherwise).
func (m *Mgmt) replicatedFeature(ctx context.Context, d Deployment) string {
	r := m.doReplicationFor(ctx, d.ID)
	if r == nil || (r.State != DOReplicated && r.State != DOBucketUnreachable) {
		return ""
	}
	h, err := m.store.GetHost(ctx, d.HostID)
	if err != nil {
		return ""
	}
	return features.DOBucket(h.Features)
}

// workloadReplicatedFeature is replicatedFeature of the workload's
// deployment on holder, its lease holder ("" when there is none).
func (m *Mgmt) workloadReplicatedFeature(ctx context.Context, tenantID, workload, holder string) string {
	if holder == "" {
		return ""
	}
	ds, err := m.store.ListDeployments(ctx, DeploymentFilter{TenantID: tenantID, Workload: workload, HostID: holder, Latest: true}, Page{Limit: 1})
	if err != nil || len(ds) == 0 {
		return ""
	}
	return m.replicatedFeature(ctx, ds[0])
}

// replicatedMove reports whether moving the workload from host from to
// host to keeps its Durable Objects: they are replicated, and to uses the
// same bucket.
func (m *Mgmt) replicatedMove(ctx context.Context, tenantID, workload, from, to string) bool {
	f := m.workloadReplicatedFeature(ctx, tenantID, workload, from)
	if f == "" {
		return false
	}
	h, err := m.store.GetHost(ctx, to)
	return err == nil && slices.Contains(h.Features, f)
}

// doBucketNeed adds the do-bucket feature placement must find on the
// workload's next host when its DO storage is replicated. A deploy that
// confirms losing state (ForceTakeover) is not held to it.
func (m *Mgmt) doBucketNeed(ctx context.Context, tenantID, workload string, force bool, need []string) []string {
	if force {
		return need
	}
	l, err := m.store.GetLease(ctx, LeaseName(tenantID, workload))
	if err != nil {
		return need
	}
	if f := m.workloadReplicatedFeature(ctx, tenantID, workload, l.Holder); f != "" && !slices.Contains(need, f) {
		return append(slices.Clone(need), f)
	}
	return need
}

// startDOFailover runs doFailoverOnce every Config.DOFailoverInterval
// until Close (never when it is 0). Every mgmt replica runs it;
// doFailoverOne serialises them per workload.
func (m *Mgmt) startDOFailover() {
	if m.cfg.DOFailoverInterval <= 0 {
		return
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		retry := map[string]time.Time{}
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-m.clock.After(m.cfg.DOFailoverInterval):
				m.doFailoverOnce(m.ctx, retry)
			}
		}
	}()
}

// doFailoverOnce moves every replicated stateful workload whose lease
// expired on a host that stopped heartbeating. retry holds, by lease name,
// when a failed workload may be tried again. It returns the moves made.
func (m *Mgmt) doFailoverOnce(ctx context.Context, retry map[string]time.Time) []DrainMove {
	var moved []DrainMove
	hosts, err := m.store.ListHosts(ctx, Page{})
	if err != nil {
		return nil
	}
	now := m.now()
	for _, h := range hosts {
		if h.Live(now) || h.Pending() || features.DOBucket(h.Features) == "" {
			continue
		}
		ds, err := m.store.Assignments(ctx, h.ID)
		if err != nil {
			continue
		}
		for _, d := range ds {
			if ctx.Err() != nil {
				return moved
			}
			name := LeaseName(d.TenantID, d.Workload)
			if now.Before(retry[name]) {
				continue
			}
			mv, err := m.doFailoverOne(ctx, h, d)
			if err != nil {
				retry[name] = now.Add(doFailoverRetry)
				m.log.Warn("DO failover: workload not moved", "tenant", d.TenantID, "workload", d.Workload, "from", h.ID, "err", err)
				continue
			}
			if mv != nil {
				delete(retry, name)
				moved = append(moved, *mv)
			}
		}
	}
	return moved
}

// doFailoverOne moves d off silent host h if it qualifies. nil, nil: it
// doesn't (yet).
func (m *Mgmt) doFailoverOne(ctx context.Context, h Host, d Deployment) (*DrainMove, error) {
	if replicaGroupOf(d) != "" {
		return nil, nil // replicas are redeployed as their group, by an operator
	}
	stateful := d.Fence
	if len(d.Bundle) > 0 {
		stateful, _ = BundleStateful(d.Bundle)
	}
	if !stateful || m.replicatedFeature(ctx, d) == "" {
		return nil, nil // stateless: unchanged; local DO storage: guarded (ADR-028 §3)
	}
	name := LeaseName(d.TenantID, d.Workload)
	if nl, ok := m.store.(nameLocker); ok {
		unlock, err := nl.LockName(ctx, "do-failover|"+name)
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
	// Under the lock: another replica may have moved it already, or the
	// host may be back.
	l, err := m.store.GetLease(ctx, name)
	if err != nil || l.Holder != h.ID {
		return nil, nil
	}
	now := m.now()
	if now.UnixMilli() < l.ExpiresAt {
		return nil, nil // the host may still be serving: wait until it has fenced
	}
	if cur, err := m.store.GetHost(ctx, h.ID); err != nil || cur.Live(now) {
		return nil, nil
	}
	// Assignments leave the bundle out; the redeploy needs all of it.
	if d, err = m.store.GetDeployment(ctx, d.ID); err != nil {
		return nil, err
	}
	resp, err := m.Deploy(ctx, DeployRequest{TenantID: d.TenantID, Workload: d.Workload, Bundle: d.Bundle,
		Namespaces: namespacesIfNoConfig(d), ContainerImages: builtFromPinned(d.TenantID, d.Containers), By: doFailoverBy})
	if err != nil {
		return nil, err
	}
	m.log.Info("DO failover: moved a replicated workload off a silent host", "tenant", d.TenantID, "workload", d.Workload,
		"from", h.ID, "to", resp.Host, "deployment", resp.DeploymentID)
	return &DrainMove{TenantID: d.TenantID, Workload: d.Workload, To: resp.Host, DeploymentID: resp.DeploymentID}, nil
}
