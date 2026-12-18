package hostd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// Purging a stopped workload's Durable Object storage (issue #834, `tw
// undeploy --purge-storage`): mgmt lists the workload in the heartbeat
// reply (PurgeDOStorage) of every host that ran it, until the host reports
// it done (PurgedDOStorage). The host deletes do/, do.img and do.epoch
// under tenants/<tenant>/workloads/<workload>/, the approvals still pending
// for it, and, with a DO bucket, the workload's replicated DO storage
// there. Everything else of the workload stays (unlike a forget,
// workloadpurge.go). A failure, or the workload running here, is retried at
// the next heartbeat; the purge is idempotent.
//
// mgmt never lists a running workload, holds a deploy of it until the live
// hosts have reported the purge, and drops a purge once the workload has
// been deployed again, so this never touches a new deployment's storage.

// doStoragePurgeState tracks purges in flight and done (zero value ready).
type doStoragePurgeState struct {
	mu      sync.Mutex
	running map[mgmtapi.WorkloadPurge]bool
	purged  map[mgmtapi.WorkloadPurge]bool // done, not yet acknowledged by mgmt
}

// done lists the purges to report in the next heartbeat.
func (s *doStoragePurgeState) done() []mgmtapi.WorkloadPurge {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]mgmtapi.WorkloadPurge, 0, len(s.purged))
	for p := range s.purged {
		out = append(out, p)
	}
	return out
}

// purgeDOStorage starts each listed purge not already running. mgmt stops
// listing one once it has the report, which is when the report is dropped.
func (h *Host) purgeDOStorage(ps []mgmtapi.WorkloadPurge) {
	s := &h.doStoragePurge
	want := map[mgmtapi.WorkloadPurge]bool{}
	for _, p := range ps {
		want[p] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for p := range s.purged {
		if !want[p] {
			delete(s.purged, p) // acknowledged
		}
	}
	for _, p := range ps {
		if s.running[p] || s.purged[p] {
			continue
		}
		if s.running == nil {
			s.running = map[mgmtapi.WorkloadPurge]bool{}
		}
		s.running[p] = true
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			err := h.purgeWorkloadDOStorage(p.TenantID, p.Workload)
			s.mu.Lock()
			delete(s.running, p)
			if err == nil {
				if s.purged == nil {
					s.purged = map[mgmtapi.WorkloadPurge]bool{}
				}
				s.purged[p] = true
			}
			s.mu.Unlock()
		}()
	}
}

// purgeWorkloadDOStorage deletes the workload's DO storage on this host
// and in the DO bucket.
func (h *Host) purgeWorkloadDOStorage(tenantID, name string) error {
	if !doStorageSafeName(tenantID, name) {
		h.log.Error("refusing to purge DO storage of a workload whose tenant ID or name is not a safe path element", "tenant", tenantID, "workload", name)
		return errors.New("unsafe tenant ID or workload name")
	}
	st := time.Now()
	var dropped int
	err := h.withIdleDOStorage(tenantID, name, func(w *workload) error {
		if err := h.removeDOStorage(w); err != nil {
			return err
		}
		dropped = h.approvals().dropPending(tenantID, name)
		return nil
	})
	if err != nil {
		h.log.Warn("workload's DO storage not purged; retrying at the next heartbeat", "tenant", tenantID, "workload", name, "err", err)
		return err
	}
	keys := 0
	if b := h.cfg.DOBucket; b != nil {
		ctx, cancel := context.WithTimeout(h.ctx, 5*time.Minute)
		n, err := b.DeleteScope(ctx, tenantID, name)
		cancel()
		if err != nil {
			h.log.Error("workload's DO storage not removed from the bucket; retrying at the next heartbeat", "tenant", tenantID, "workload", name, "deleted", n, "err", err)
			return err
		}
		keys = n
	}
	h.log.Info("workload's DO storage purged from this host", "tenant", tenantID, "workload", name,
		"approvals_dropped", dropped, "bucket_keys", keys, "ms", time.Since(st).Milliseconds())
	return nil
}

// doStorageSafeName reports whether tenantID and name are safe path elements.
func doStorageSafeName(tenantID, name string) bool {
	return tenantIDRE.MatchString(tenantID) && !strings.Contains(tenantID, "..") && bundle.ValidWorkload(name)
}

// errDOStorageInUse: the workload is assigned to or running on this host.
var errDOStorageInUse = errors.New("the workload is assigned to or running on this host")

// withIdleDOStorage runs fn on the workload (its entry, or a bare one)
// while it is neither assigned here by the last assignment sync nor
// running, and no sync or deploy can start it meanwhile: it holds the sync
// lock, and the workload's deploy lock if it has an entry.
func (h *Host) withIdleDOStorage(tenantID, name string, fn func(*workload) error) error {
	key := tenantID + "/" + name
	h.syncMu.Lock()
	defer h.syncMu.Unlock()
	if assigned, synced := h.doStorageGC.isAssigned(key); !synced || assigned {
		return errDOStorageInUse
	}
	h.mu.Lock()
	w := h.workloads[key]
	h.mu.Unlock()
	if w == nil {
		return fn(&workload{h: h, tenantID: tenantID, name: name})
	}
	w.deployMu.Lock()
	defer w.deployMu.Unlock()
	if w.current() != nil || w.isActive() {
		return errDOStorageInUse
	}
	return fn(w)
}

// removeDOStorage deletes w's DO storage on this host: the directory, the
// microVM volume and the epoch record.
func (h *Host) removeDOStorage(w *workload) error {
	dir := h.doStorageDir(w)
	var errs []error
	if err := os.RemoveAll(filepath.Join(dir, "do")); err != nil {
		errs = append(errs, err)
	}
	for _, f := range []string{"do.img", "do.epoch"} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("deleting DO storage: %w", err)
	}
	return nil
}
