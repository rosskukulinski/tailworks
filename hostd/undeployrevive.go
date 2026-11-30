package hostd

// Deploying a workload again on a host after undeploy (issue #577).
//
// An undeploy kills every object of the workload, its entry node
// included, and a deploy after it makes mgmt forget them all
// (mgmt/redeploy.go). This host forgets its tombstones once the workload
// is no longer assigned here (unassignedtombstones.go), but an undeploy
// and a deploy again in quick succession can land between two syncs: the
// host then sees only a new deployment, and its tombstones would keep
// refusing (admit "killed") every name mgmt released. A recreated entry
// node is the sign: mgmt keeps a workload's entry node killed until it
// forgets all of the workload's killed objects at once, so when deploy's
// ensure creates the entry node again where it was a tombstone, the
// workload's other tombstones go too. mgmt stays the authority: a name it
// still keeps killed is refused by CreateObject (410) whatever the host
// remembers.
//
// The objects' own storage is kept (the lease stayed on this host;
// dostorage.go). Their kill markers in it are cleared by the platform
// once hostd vouches for the object again (gen/js/platform.js
// hostRevived).

// entryKilled reports whether w's entry node is a killed tombstone here.
func (h *Host) entryKilled(w *workload) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.killedLocked(objKey(w.tenantID, w.name, "", w.name)) // admitkill.go
}

// forgetRevivedTombstones drops w's tombstones after its entry node was
// created again (wasKilled: entryKilled before deploy's ensure).
func (h *Host) forgetRevivedTombstones(w *workload, wasKilled bool) {
	if !wasKilled {
		return
	}
	n := h.forgetTombstones(func(o *object) bool { return o.TenantID == w.tenantID && o.Workload == w.name })
	h.log.Info("workload deployed again after undeploy: forgot its killed objects", "workload", w.name, "objects", n)
}
