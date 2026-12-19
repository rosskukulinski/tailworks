package hostd

import "context"

// SyncPublicNow runs one assignment sync's decisions for the workloads this
// host already has, synchronously: a deploy for an assignment that is new
// (started in the background, as the sync does, and counted), otherwise
// the public reconcile, which it waits for (#1143). It returns the number
// of deploys it started.
func (h *Host) SyncPublicNow(ctx context.Context) (int, error) {
	as, err := h.mgmt.Assignments(ctx, h.cfg.HostID)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, a := range as {
		h.mu.Lock()
		w := h.workloads[a.TenantID+"/"+a.Workload]
		h.mu.Unlock()
		if w == nil {
			continue
		}
		if w.wantDeploy(a) {
			n++
			go h.deploy(w, a)
			continue
		}
		h.applyPublic(w, a.DeploymentID, a.Public)
	}
	return n, nil
}
