package hostd

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/r2"
	"github.com/rosskukulinski/tailworks/internal/replicaname"
)

// A forgotten workload's R2 blobs and request logs (#840 follow-up): mgmt
// deletes the workload's R2 bucket indexes when it forgets it
// (mgmt/workloadforgetdata.go), so its blobs are referenced by nothing.
// The host purge removes them at once, as the tenant purge does for a
// tenant (purgeTenantR2); a host that never ran the workload but holds
// some (another replica's host, with the fs backend) loses them to the R2
// sweep (hostd/r2/sweep.go). A replica's buckets are its group's
// (r2Group), so forgetting a replica removes no blobs.

// workloadR2Purger is a blob backend that can delete a workload's blobs.
type workloadR2Purger interface {
	DeleteWorkload(ctx context.Context, tenant, workload string) error
}

// purgeWorkloadR2 removes the forgotten workload's R2 blobs
// ("t/<tenant>/w/<workload>/…", r2.Name). The caller has checked both
// names as path elements.
func (h *Host) purgeWorkloadR2(tenantID, name string) error {
	if _, ok := replicaname.Group(name); ok {
		return nil
	}
	switch b := h.cfg.R2.(type) {
	case nil:
		return nil
	case *r2.FS:
		return os.RemoveAll(filepath.Join(b.Root, "t", tenantID, "w", name))
	case workloadR2Purger:
		ctx, cancel := context.WithTimeout(h.ctx, 5*time.Minute)
		defer cancel()
		return b.DeleteWorkload(ctx, tenantID, name)
	default:
		h.log.Warn("forgotten workload's R2 blobs stay in the operator's bucket (this backend cannot list them); delete the prefix by hand",
			"tenant", tenantID, "workload", name, "backend", b.String(), "prefix", "t/"+tenantID+"/w/"+name+"/")
		return nil
	}
}

// purgeWorkloadLogs removes the forgotten workload's request logs
// (RequestLogPath and its rotated copy).
func (h *Host) purgeWorkloadLogs(tenantID, name string) error {
	p := h.RequestLogPath(tenantID, name)
	for _, f := range []string{p, p + ".1"} {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
