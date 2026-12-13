package hostd

import (
	"context"
	"sync"
	"time"

	"github.com/rosskukulinski/tailworks/netd"
)

// fenceLinger is how long a node whose flows closeNodes reset stays up,
// serving nothing, before it closes (netd KillOptions.Linger): ample time
// on a loaded host for the caller's next write or retransmission (RTO
// 200 ms and up) to reach it and draw a RST.
const fenceLinger = 5 * time.Second

// closeNodes takes w's nodes off the tailnet (state kept, so they rejoin if
// the workload comes back here): netd resets every flow they carry.
//
// undeploy does this before it stops workerd when w fences (it holds
// Durable Objects, #572). Its lease is gone by then (revoked, fenced, or no
// longer assigned here), so another copy may already own the objects'
// state. Stopping workerd first gives it a graceful drain (SIGTERM, up to
// 3 s) during which it keeps answering what is already open: WebSocket
// messages on upgraded connections and in-flight requests, which the stall
// fence (stallfence.go) doesn't gate. A stateless workload keeps the drain.
//
// The nodes close concurrently. A Kill aborts its flows within milliseconds
// but then keeps the node up for the RSTs to leave (KillFlushDelay, longer
// on a loaded machine). Closing the nodes in turn left the last one
// answering open WebSockets until every earlier kill was done (#653).
//
// A node that had flows then stays up for fenceLinger before it closes. The
// RST that tells a caller its flow is gone is sent once: the node used to
// close 50 ms after the abort, so a caller whose RST left later than that
// (a loaded host) or was lost never learned of the reset, and its socket
// stayed open until its own TCP timeout (#1101). While the node is up,
// netstack answers the caller's next segment with another RST. If the
// workload comes back here first, its nodes rejoin at once (endLingers).
func (h *Host) closeNodes(w *workload, t *tenant, reason string) {
	var wg sync.WaitGroup
	for _, o := range h.objectsOf(w.tenantID, w.name) {
		h.mu.Lock()
		live := o.live
		o.live = false
		if o.Status == statusReady || o.Status == statusPending {
			o.Status = statusPending
			o.readyCh = make(chan struct{})
		}
		h.mu.Unlock()
		if live {
			wg.Go(func() {
				t.reg.Kill(context.Background(), o.NetdID, netd.KillOptions{Reason: reason, KeepState: true, SkipDelete: true, Linger: fenceLinger})
			})
		}
	}
	wg.Wait()
}

// endLingers closes w's nodes that closeNodes left lingering, before they
// rejoin (rejoinObjects): each one's state dir is the one it rejoins from.
// netd's Create would close it too, but under h.mu and one node at a time.
func (h *Host) endLingers(w *workload) {
	h.mu.Lock()
	t := h.tenants[w.tenantID]
	var ids []string
	for _, o := range h.objects {
		if o.TenantID == w.tenantID && o.Workload == w.name && !o.live && !o.terminal() {
			ids = append(ids, o.NetdID)
		}
	}
	h.mu.Unlock()
	if t == nil {
		return
	}
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() { t.reg.EndLinger(id) })
	}
	wg.Wait()
}
