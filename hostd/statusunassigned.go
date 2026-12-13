package hostd

// The host's status leaves out the workloads it stopped because they are
// no longer assigned here: undeployed, or moved to another host (#835).
//
// A revoked lease or an assignment sync that no longer lists a workload
// stops it, but the entry stays in h.workloads: it holds deployMu and the
// per-workload state (cron seed, DO epoch, approvals) a quick redeploy
// uses. Without this filter `tw status` would list every workload ever
// deployed here as "✗ stopped · lease revoked" until hostd restarts.
//
// The decision is whether the workload is still assigned, not why it
// stopped: a workload fenced on heartbeat loss is stopped but still
// assigned (the sync that would say otherwise can't run), and the operator
// must see it.

// setStatusUnassigned records, after a successful assignment sync, which
// of this host's workloads ("<tenant>/<workload>") the sync did not list
// (assigned is what it did list).
func (h *Host) setStatusUnassigned(assigned map[string]bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	un := map[string]bool{}
	for k := range h.workloads {
		if !assigned[k] {
			un[k] = true
		}
	}
	h.purge.setUnassigned(un) // purge.go: in this h.mu hold, so syncs store in order
}

// dropStatusUnassigned leaves out of wls the workloads that are not live
// and that the last successful assignment sync did not list. A workload
// added since that sync (a new assignment) is kept.
func (h *Host) dropStatusUnassigned(wls []WorkloadStatus) []WorkloadStatus {
	un := h.purge.unassigned() // purge.go
	if len(un) == 0 {
		return wls
	}
	out := wls[:0]
	for _, ws := range wls {
		if un[ws.TenantID+"/"+ws.Workload] && !liveStatus(ws.Status) {
			continue
		}
		out = append(out, ws)
	}
	return out
}
