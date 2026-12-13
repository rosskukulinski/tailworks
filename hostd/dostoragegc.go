package hostd

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// Stale DO storage copies (issue #834).
//
// A workload's DO storage stays on a host after the workload stops
// running there. That is deliberate after an undeploy: a deploy again on
// the same host resumes it (#577). But once the lease has gone to another
// host, this copy can never be served again: if the workload ever comes
// back, prepareDOStorage discards it because it predates the lease's run
// here (#565, docs/locks.md). Until then it only takes disk space.
//
// So every doStorageReportEvery the host reports (HeartbeatRequest.
// DOStorage) the copies it holds for workloads the last assignment sync
// did not list and that don't run here, each with the epoch in its
// do.epoch. mgmt answers with the ones whose lease another host has held
// since that epoch (StaleDOStorage), and the host deletes each that is
// still unassigned, idle and at that epoch (withIdleDOStorage). Copies
// without a do.epoch (written before #565) are never reported: kept, as
// prepareDOStorage keeps them.
//
// A workload replicated to a bucket (ADR-056) restores from the bucket
// wherever it runs, so its local copy is a cache: deleting it loses
// nothing, and the bucket is not touched here.

// doStorageReportEvery is how often the host reports its unassigned copies.
const doStorageReportEvery = 5 * time.Minute

// doStorageGCState is the last sync's assignments and the report pacing
// (zero value ready).
type doStorageGCState struct {
	mu       sync.Mutex
	assigned map[string]bool // nil until the first successful sync
	reported time.Time
}

// setAssigned records what the last successful assignment sync listed
// ("<tenant>/<workload>").
func (s *doStorageGCState) setAssigned(assigned map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.assigned = assigned
}

// isAssigned reports whether the last sync listed key (synced: there was one).
func (s *doStorageGCState) isAssigned(key string) (assigned, synced bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.assigned[key], s.assigned != nil
}

// doStorageReport lists this host's copies of the DO storage of workloads
// not assigned or running here, when a report is due (nil otherwise).
func (h *Host) doStorageReport() []mgmtapi.DOStorageCopy {
	s := &h.doStorageGC
	s.mu.Lock()
	if s.assigned == nil || time.Since(s.reported) < doStorageReportEvery {
		s.mu.Unlock()
		return nil
	}
	s.reported = time.Now()
	assigned := s.assigned
	s.mu.Unlock()
	tenants, _ := os.ReadDir(filepath.Join(h.cfg.DataDir, "tenants"))
	var out []mgmtapi.DOStorageCopy
	for _, t := range tenants {
		if !t.IsDir() || !tenantIDRE.MatchString(t.Name()) {
			continue
		}
		wls, _ := os.ReadDir(filepath.Join(h.tenantDir(t.Name()), "workloads"))
		for _, wd := range wls {
			key := t.Name() + "/" + wd.Name()
			if !wd.IsDir() || !doStorageSafeName(t.Name(), wd.Name()) || assigned[key] {
				continue
			}
			h.mu.Lock()
			w := h.workloads[key]
			h.mu.Unlock()
			if w != nil && (w.current() != nil || w.isActive()) {
				continue
			}
			epoch, ok := h.readDOEpoch(&workload{h: h, tenantID: t.Name(), name: wd.Name()})
			if !ok {
				continue
			}
			out = append(out, mgmtapi.DOStorageCopy{TenantID: t.Name(), Workload: wd.Name(), Epoch: epoch})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TenantID != out[j].TenantID {
			return out[i].TenantID < out[j].TenantID
		}
		return out[i].Workload < out[j].Workload
	})
	return out
}

// deleteStaleDOStorage deletes the copies mgmt says can never be served
// again, in the background.
func (h *Host) deleteStaleDOStorage(cs []mgmtapi.DOStorageCopy) {
	if len(cs) == 0 {
		return
	}
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		for _, c := range cs {
			h.deleteStaleDOStorageCopy(c)
		}
	}()
}

// errDOStorageRewritten: the copy's epoch changed since it was reported.
var errDOStorageRewritten = errors.New("DO storage written again since it was reported")

func (h *Host) deleteStaleDOStorageCopy(c mgmtapi.DOStorageCopy) {
	if !doStorageSafeName(c.TenantID, c.Workload) {
		return
	}
	var dropped int
	err := h.withIdleDOStorage(c.TenantID, c.Workload, func(w *workload) error {
		if epoch, ok := h.readDOEpoch(w); !ok || epoch != c.Epoch {
			return errDOStorageRewritten
		}
		if err := h.removeDOStorage(w); err != nil {
			return err
		}
		dropped = h.approvals().dropPending(c.TenantID, c.Workload)
		return nil
	})
	switch {
	case errors.Is(err, errDOStorageInUse), errors.Is(err, errDOStorageRewritten):
		// Assigned here again or rewritten since: not stale any more.
	case err != nil:
		h.log.Warn("stale DO storage not deleted; retrying at the next report", "tenant", c.TenantID, "workload", c.Workload, "err", err)
	default:
		h.log.Info("deleted stale DO storage: the workload's lease went to another host, so this copy can never be served again",
			"tenant", c.TenantID, "workload", c.Workload, "stored_epoch", c.Epoch, "pending_approvals_dropped", dropped)
	}
}
