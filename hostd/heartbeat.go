package hostd

import (
	"context"
	"sort"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

func (h *Host) loop() {
	defer h.wg.Done()
	t := time.NewTicker(h.cfg.HeartbeatEvery)
	defer t.Stop()
	h.tick()
	for {
		select {
		case <-h.ctx.Done():
			return
		case <-t.C:
		case <-h.syncNow:
		}
		h.tick()
	}
}

func (h *Host) tick() {
	defer h.maintainPools()
	ctx, cancel := context.WithTimeout(h.ctx, 10*time.Second)
	defer cancel()
	// Freshness counts from when the heartbeat left, not when its answer came
	// back: an answer that waited out a stall says nothing about now (#501).
	sent := time.Now()
	if err := h.heartbeat(ctx); err != nil {
		if h.ctx.Err() != nil {
			return
		}
		h.log.Warn("heartbeat failed", "err", err)
		h.assign.invalidate() // assignsync.go: list at the next good heartbeat
		if e, ok := mgmtapi.AsError(err); ok && e.Status == 404 {
			h.register(ctx)
		}
		h.mu.Lock()
		stale := h.cfg.FenceAfter > 0 && time.Since(h.lastHB) > h.cfg.FenceAfter && !h.fenced
		if stale {
			h.fenced = true
		}
		h.mu.Unlock()
		if stale {
			h.log.Error("no successful heartbeat; self-fencing stateful workloads (stateless keep serving)", "after", h.cfg.FenceAfter)
			h.stopConsumers() // queuefence.go: no claim while fenced (#140)
			h.fenceStateful("heartbeat lost")
		}
		return
	}
	h.mu.Lock()
	h.lastHB, h.fenced = sent, false
	h.mu.Unlock()
	if h.assign.needed() { // assignsync.go (#898): the version, a push or the refresh asks for it
		if err := h.syncAssignments(ctx); err != nil {
			if h.ctx.Err() == nil {
				h.log.Warn("assignment sync failed", "err", err)
			}
		} else {
			h.assign.synced()
		}
	}
	h.flushAudit(ctx)
	h.retryReleases(ctx)
}

func (h *Host) heartbeat(ctx context.Context) error {
	resp, err := h.mgmt.Heartbeat(ctx, h.cfg.HostID, h.heartbeatRequest())
	if err != nil {
		return err
	}
	h.assign.heartbeat(resp.AssignmentsVersion, resp.AssignmentsChanged) // assignsync.go
	for _, id := range resp.RevokeObjects {
		go h.killLocal(id, "revoked by mgmt")
	}
	h.purgeTenants(resp.PurgeTenants) // tenantpurge.go
	h.purgeWorkloads(resp.PurgeWorkloads)
	h.purgeDOStorage(resp.PurgeDOStorage)       // dostoragepurge.go (#834)
	h.deleteStaleDOStorage(resp.StaleDOStorage) // dostoragegc.go (#834)
	if len(resp.Revoke) > 0 {
		h.revoke(resp.Revoke)
	}
	return nil
}

// heartbeatRequest is the heartbeat body: usage, live nodes, workloads, deployment
// statuses and the leases of the live deployments.
func (h *Host) heartbeatRequest() mgmtapi.HeartbeatRequest {
	usage := h.usage()
	req := mgmtapi.HeartbeatRequest{Leases: []mgmtapi.Lease{}, Usage: &usage, Containers: h.containers.running()}
	req.PurgedTenants = h.purge.purgedTenants() // purge.go
	req.PurgedWorkloads = h.purge.purgedWorkloads()
	req.PurgedDOStorage = h.doStoragePurge.done() // dostoragepurge.go (#834)
	req.DOStorage = h.doStorageReport()           // dostoragegc.go (#834)
	h.mu.Lock()
	for _, o := range h.objects {
		if o.Status == statusReady {
			req.LiveNodes++
		}
	}
	keys := make([]string, 0, len(h.workloads))
	for k := range h.workloads {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	wls := make([]*workload, 0, len(keys))
	for _, k := range keys {
		wls = append(wls, h.workloads[k])
	}
	h.mu.Unlock()
	for _, w := range wls {
		st := w.statusSnapshot()
		if st.DeploymentID == "" {
			continue
		}
		req.Deployments = append(req.Deployments, st)
		if liveStatus(st.Status) { // restart.go: a crash-looping workload keeps its lease
			req.Workloads++
			req.Leases = append(req.Leases, mgmtapi.Lease{Namespace: w.lease(), Epoch: w.epochNow()})
		}
	}
	return req
}
