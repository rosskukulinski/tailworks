package hostd

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/netd"
)

// Re-confirming a non-live local object with mgmt before its node restarts
// (#593).
//
// A host keeps a workload's objects (and their node state) when the
// workload leaves it, so they rejoin if it comes back. But mgmt purges every
// object of a workload at an undeploy and tells only the lease holder. A
// host the workload had moved away from still has the old objects, and when
// the workload was deployed onto it again, ensure restarted the old entry
// node: its ready report got not_found and the endpoint stayed pending.
//
// So ensure asks mgmt (CreateObject for the object's identity) before it
// restarts a non-live object, once per deployment. mgmt answers with the
// same object (restart it from its saved state, as before) or, after a
// purge, a new one (the stale local object and its node state go). When
// mgmt can't be reached, or answers with a server error, the local object
// restarts anyway: a host that restarts while mgmt is down keeps serving
// from local state (fail-static). A live object never gets here, so the
// request path costs nothing.

// reconfirmTimeout bounds the mgmt call, so a host cut off from mgmt
// falls back to its local state without holding the caller long.
const reconfirmTimeout = 10 * time.Second

// reconfirmDueLocked reports whether ensure must ask mgmt about o before
// restarting its node, and if so registers the call under key (so a
// concurrent ensure waits for it). h.mu must be held.
func (h *Host) reconfirmDueLocked(w *workload, o *object, key string) *createCall {
	w.mu.Lock()
	dep := w.deploymentID
	w.mu.Unlock()
	if o.reconfirmedFor == dep {
		return nil // already asked for this deployment (a join failure since: retryNode's business)
	}
	c := &createCall{done: make(chan struct{})}
	h.creating[key] = c
	return c
}

// reconfirm asks mgmt for old's identity and returns the object to use:
// old (its node started), or a new object when mgmt purged old.
func (h *Host) reconfirm(ctx context.Context, c *createCall, key string, w *workload, old *object, class, name string, parent *object, caps json.RawMessage, ttl, actingFor string) (*object, error) {
	w.mu.Lock()
	dep := w.deploymentID
	w.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, reconfirmTimeout)
	// create returns old (and starts its node) when mgmt answers with its
	// ID, or makes the new object mgmt answers with.
	o, err := h.create(cctx, w, class, name, parent, caps, ttl, actingFor)
	cancel()
	if err != nil && reconfirmFallsBack(err) {
		h.log.Warn("mgmt unreachable to re-confirm an object; restarting it from local state", "object", old.ID, "err", err)
		o, err = old, nil
		h.endLinger(old.TenantID, old.NetdID) // lingerend.go (#1111): a fenced node may still linger
		h.mu.Lock()
		if h.byKey[key] == old && !old.live && !old.terminal() && w.isActive() {
			h.startNodeLocked(old)
		}
		h.mu.Unlock()
	}
	if err == nil && o != old {
		h.log.Info("mgmt purged the local object; replaced it", "object", old.ID, "new", o.ID, "class", class, "name", name)
		h.dropStaleObject(old)
	}
	h.mu.Lock()
	if o != nil {
		o.reconfirmedFor = dep
	}
	delete(h.creating, key)
	c.o, c.err = o, err
	close(c.done)
	h.mu.Unlock()
	return o, err
}

// reconfirmFallsBack: the local object restarts without mgmt's word when
// mgmt didn't answer (transport error, timeout) or failed on its side
// (5xx). A 4xx is mgmt's answer (killed, lease_lost, ...) and is returned,
// as for a new object; so is a local refusal (apiError).
func reconfirmFallsBack(err error) bool {
	if me, ok := mgmtapi.AsError(err); ok {
		return me.Status >= 500
	}
	var ae *apiError
	return !errors.As(err, &ae)
}

// dropStaleObject forgets a local object mgmt no longer has and removes its
// node (and saved state): the identity has a new object now. A live node
// whose flows the kill resets lingers, as a fenced one does (fenceLinger,
// #1101), so a caller whose RST was lost is reset by its next segment. The
// new object came with another object ID from mgmt, so its node has
// another ID and state dir, which the linger can't touch. One exception:
// old was killed during its reconfirm (killLocal leaves live set) and mgmt
// made the identity again under the same ID, so create replaced old. The
// node ID is the newer object's then, and netd isn't called for it.
func (h *Host) dropStaleObject(old *object) {
	h.mu.Lock()
	if h.objects[old.ID] == old {
		h.forgetLocked(old)
	}
	live := old.live
	owner := h.byNetd[old.NetdID] // a newer object, if create replaced old under the same ID
	old.live, old.Status = false, statusKilled
	old.bumpNodeGenLocked() // an awaitNode in flight leaves it alone
	ch := old.readyCh
	t := h.tenants[old.TenantID]
	h.mu.Unlock()
	if ch != nil {
		closeOnce(ch)
	}
	h.saveObjects()
	if owner != nil && owner != old {
		h.log.Info("stale object's node is a newer object's now; left alone", "object", old.ID, "node", old.NetdID)
		return
	}
	if t == nil || t.reg == nil {
		return
	}
	if live {
		if _, err := t.reg.Kill(context.Background(), old.NetdID, netd.KillOptions{Reason: "object purged by mgmt", SkipDelete: true, Linger: fenceLinger}); err != nil && !errors.Is(err, netd.ErrNotFound) {
			h.log.Warn("stale object node kill failed", "object", old.ID, "err", err)
		}
		return
	}
	if err := t.reg.RemoveState(old.NetdID); err != nil {
		h.log.Warn("stale object node state kept", "object", old.ID, "err", err)
	}
}
