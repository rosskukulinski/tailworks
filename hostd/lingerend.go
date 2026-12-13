package hostd

// A killed node's tombstone or linger ends outside h.mu (#1111).
//
// netd keeps a killed node up for a while: killLocal's tombstone
// (KillTombstone) and the fence's linger (fenceLinger, #1101). The same
// node ID can start again meanwhile: the fenced object itself when its
// workload comes back, or a new object of a killed identity under its
// deterministic ID (#364). netd's Create then closes the old node first,
// synchronously, which takes about 200 ms. startNodeLocked runs Create
// under h.mu, so every hostd path that needs h.mu would wait out that
// close, node by node.
//
// So a path that knows before it takes h.mu which node it may start ends
// the old one first (endLinger): create, reconfirm's fallback restart and
// applyPublic's restart. rejoinObjects does it for a workload's objects
// (endLingers). Create's own early end stays the backstop, and is all
// there is where the node is known only under h.mu (ensure's restart of a
// non-live object; an existing object on a pool node, whose node ID is
// the pool node's) or where only a check under h.mu says whether the node
// starts at all (retryNode): an end before that check could cut a fenced
// node's linger short while its workload is away. onNodeRejected restarts
// a node that netd has closed already, not one a kill keeps up.
//
// netd ends a node once, and a caller that comes while another one's end
// is under way waits for it: so Create, under h.mu, never starts a node
// while an end outside h.mu still closes the old one on the same dir.

// endLinger closes node netdID of tenantID now if a kill's tombstone or
// linger still keeps it up (netd EndLinger, a no-op otherwise), and
// returns once it is closed. h.mu must not be held.
func (h *Host) endLinger(tenantID, netdID string) {
	h.mu.Lock()
	t := h.tenants[tenantID]
	h.mu.Unlock()
	if t != nil && t.reg != nil {
		t.reg.EndLinger(netdID)
	}
}
