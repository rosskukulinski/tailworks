package hostd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// A move back to a host starts the workload's Durable Objects empty
// (issue #565).
//
// DO storage lives on this host's disk (<tenant>/workloads/<w>/do, or the
// microVM tier's do.img volume) and doesn't move with the lease. When the
// workload comes back to a host that ran it before, that copy is from an
// older run: the newer copy's writes, if any, are on the other host, and
// its objects (Workflow instances, approvals, lock holders) ended for the
// user when the lease left. So the host discards it and starts empty, as
// a host that never ran the workload does (docs/locks.md).
//
// mgmt says where the lease's current run on this host began
// (Assignment.leaseSince, mgmt/leasesince.go): the epoch at which it came
// here from another host. The host records the epoch it last started the
// workload at in do.epoch, next to the storage. Storage recorded at an
// epoch below leaseSince is from an earlier run. Everything else keeps the
// storage: restarts and redeploys, and an undeploy then a deploy again on
// the same host (#577; the lease never went to another host), as do
// storage without a do.epoch (written before this release) and an older
// mgmt that sends no leaseSince.
//
// The approvals still pending for the workload here go with the storage:
// their instances are gone, so they can't be decided.

// doEpochFormat is do.epoch's record version (ADR-041 §4). A newer one
// is not read: the storage is kept, as without a record.
const doEpochFormat = 1

// doEpochFile is the do.epoch record.
type doEpochFile struct {
	V     int   `json:"v"`
	Epoch int64 `json:"epoch"`
}

func (h *Host) doStorageDir(w *workload) string {
	return filepath.Join(h.tenantDir(w.tenantID), "workloads", w.name)
}

// readDOEpoch returns the epoch in w's do.epoch (ok false: none, or unreadable).
func (h *Host) readDOEpoch(w *workload) (int64, bool) {
	b, err := os.ReadFile(filepath.Join(h.doStorageDir(w), "do.epoch"))
	if err != nil {
		return 0, false
	}
	var f doEpochFile
	if json.Unmarshal(b, &f) != nil || f.V > doEpochFormat || f.Epoch <= 0 {
		return 0, false
	}
	return f.Epoch, true
}

func (h *Host) writeDOEpoch(w *workload, epoch int64) error {
	dir := h.doStorageDir(w)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(doEpochFile{V: doEpochFormat, Epoch: epoch})
	tmp := filepath.Join(dir, "do.epoch.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "do.epoch"))
}

// doStorageStale reports whether storage recorded at epoch last (ok: there
// is a record) is from a run before since.
func doStorageStale(last int64, ok bool, since int64) bool {
	return ok && since > 0 && last < since
}

// prepareDOStorage runs before deploy starts a's workerd: it discards w's
// DO storage if it is from an earlier run of the lease on this host, then
// records a's epoch. It never touches the storage of a running instance.
// An error (the storage could not be removed) fails the deploy: the
// workload must not resume part of an old copy.
func (h *Host) prepareDOStorage(w *workload, a mgmtapi.Assignment) error {
	last, ok := h.readDOEpoch(w)
	if doStorageStale(last, ok, a.LeaseSince) {
		if w.current() != nil {
			// A running instance means this run wrote it: nothing to discard.
			h.log.Warn("DO storage looks stale but an instance is running; kept", "workload", w.name, "stored_epoch", last, "lease_since", a.LeaseSince)
		} else if err := h.discardDOStorage(w, last, a.LeaseSince); err != nil {
			return err
		}
	}
	if !ok || a.Epoch > last {
		if err := h.writeDOEpoch(w, a.Epoch); err != nil {
			h.log.Warn("recording the DO storage epoch failed", "workload", w.name, "epoch", a.Epoch, "err", err)
		}
	}
	return nil
}

// discardDOStorage removes w's DO storage (directory and microVM volume)
// and the approvals still pending for it here.
func (h *Host) discardDOStorage(w *workload, last, since int64) error {
	dir := h.doStorageDir(w)
	var errs []error
	if err := os.RemoveAll(filepath.Join(dir, "do")); err != nil {
		errs = append(errs, err)
	}
	if err := os.Remove(filepath.Join(dir, "do.img")); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("discarding DO storage from an earlier run on this host: %w", err)
	}
	dropped := h.approvals().dropPending(w.tenantID, w.name)
	h.log.Info("discarded DO storage from an earlier run on this host: the workload moved away and back, so its objects start empty",
		"workload", w.name, "stored_epoch", last, "lease_since", since, "pending_approvals_dropped", dropped)
	return nil
}

// dropPending forgets the pending approvals of (tenantID, workload) and
// returns how many went. Decided ones stay (history).
func (s *approvalStore) dropPending(tenantID, workload string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for k, a := range s.m {
		if a.TenantID == tenantID && a.Workload == workload && a.Status == ApprovalPending && !s.deciding[k] {
			delete(s.m, k)
			n++
		}
	}
	if n > 0 {
		s.saveLocked()
	}
	return n
}
