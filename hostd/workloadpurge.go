package hostd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// Forgotten workloads (issue #840, `tw undeploy --forget`): mgmt lists a
// forgotten workload in the heartbeat reply (PurgeWorkloads) of every host
// that ran it, until the host reports it purged (PurgedWorkloads). Purging
// stops the workload if it somehow still runs here, drops its entry, and
// removes tenants/<tenant>/workloads/<workload>/ (its Durable Object
// storage, do/ or do.img, and everything else under it), its R2 blobs and
// request logs (workloadpurge_r2.go) and, with a DO bucket, the workload's
// replicated DO storage there. A failure is logged
// and retried at the next heartbeat; the purge is idempotent.
//
// mgmt never lists a workload that has been deployed again (its data is
// the new deployment's), and holds a deploy of the name until the live
// hosts have reported the purge, so this never touches a new deployment.

// purgeWorkloads starts the purge of each listed workload not already
// purging. mgmt stops listing one once it has the report, which is when
// the report is dropped here.
func (h *Host) purgeWorkloads(ps []mgmtapi.WorkloadPurge) {
	for _, p := range h.purge.startWorkloadPurges(ps) { // purge.go
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			err := h.purgeWorkload(p.TenantID, p.Workload)
			h.purge.endWorkloadPurge(p, err)
		}()
	}
}

// purgeWorkload removes everything of the forgotten workload on this host.
func (h *Host) purgeWorkload(tenantID, name string) error {
	if !tenantIDRE.MatchString(tenantID) || strings.Contains(tenantID, "..") || !bundle.ValidWorkload(name) {
		h.log.Error("refusing to purge a workload whose tenant ID or name is not a safe path element", "tenant", tenantID, "workload", name)
		return errors.New("unsafe tenant ID or workload name")
	}
	st := time.Now()
	key := tenantID + "/" + name
	h.mu.Lock()
	var objs []string
	for _, o := range h.objects {
		if o.TenantID == tenantID && o.Workload == name {
			objs = append(objs, o.ID)
		}
	}
	w := h.workloads[key]
	delete(h.workloads, key)
	h.mu.Unlock()
	for _, oid := range objs {
		h.killLocal(oid, "workload forgotten")
	}
	if w != nil {
		h.undeploy(w, "workload forgotten")
	}
	h.mu.Lock()
	for _, o := range h.objects {
		if o.TenantID == tenantID && o.Workload == name {
			h.forgetLocked(o)
		}
	}
	h.mu.Unlock()
	h.saveObjects()
	dropped := h.approvals().dropPending(tenantID, name)
	if err := os.RemoveAll(filepath.Join(h.tenantDir(tenantID), "workloads", name)); err != nil {
		h.log.Error("forgotten workload's files not removed; retrying at the next heartbeat", "tenant", tenantID, "workload", name, "err", err)
		return err
	}
	keys := 0
	if b := h.cfg.DOBucket; b != nil {
		ctx, cancel := context.WithTimeout(h.ctx, 5*time.Minute)
		n, err := b.DeleteScope(ctx, tenantID, name)
		cancel()
		if err != nil {
			h.log.Error("forgotten workload's DO storage not removed from the bucket; retrying at the next heartbeat", "tenant", tenantID, "workload", name, "deleted", n, "err", err)
			return err
		}
		keys = n
	}
	if err := h.purgeWorkloadR2(tenantID, name); err != nil { // and its request logs: workloadpurge_r2.go
		h.log.Error("forgotten workload's R2 blobs not removed; retrying at the next heartbeat", "tenant", tenantID, "workload", name, "err", err)
		return err
	}
	if err := h.purgeWorkloadLogs(tenantID, name); err != nil {
		h.log.Error("forgotten workload's request logs not removed; retrying at the next heartbeat", "tenant", tenantID, "workload", name, "err", err)
		return err
	}
	h.log.Info("forgotten workload purged from this host", "tenant", tenantID, "workload", name, "objects", len(objs), "running", w != nil,
		"approvals_dropped", dropped, "bucket_keys", keys, "ms", time.Since(st).Milliseconds())
	return nil
}
