package hostd

import (
	"context"
	"strings"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
)

// A workload's entry node is named after the workload (issue #714,
// mgmt/workloadname.go): mgmt sends the name in Assignment.WorkloadHostname
// and names new entry nodes so. An entry node that already exists under
// another name (its ID-derived name from before, or the workload added or
// removed public routes) is renamed in place when a deployment of it
// starts here: the node's own LocalAPI (netd SetHostname, as for pool
// nodes), then a ready report with the new MagicDNS name, so mgmt (and
// service bindings, which resolve the MagicDNS name) follow.
//
// If control gives the node another name than asked (a device that isn't
// tailworks' holds it: MagicDNS would append "-1"), the node goes back to
// its old name, which callers already use.

// entryRenameTimeout bounds the rename (the node's ready wait included);
// the deploy goes on without it when it runs out.
const entryRenameTimeout = 20 * time.Second

// prefixedHostname is mgmt's node name with this host's -hostname-prefix
// (per-run test names, tw up's "tw-"), as a DNS label.
func (h *Host) prefixedHostname(name string) string {
	hn := name
	if p := h.cfg.HostnamePrefix; p != "" && !strings.HasPrefix(hn, p) {
		hn = label(p + hn)
		if len(hn) > 63 {
			hn = strings.TrimRight(hn[:63], "-")
		}
	}
	return hn
}

// renameEntryBeforePublic renames w's entry node to the latest
// assignment's name before its public node is created: a workload that
// just declared public routes hands the workload name to the public node,
// and an assignment sync may create that node while the deploy that
// renames the entry node is still starting.
func (h *Host) renameEntryBeforePublic(w *workload) {
	w.mu.Lock()
	want := w.entryHostname
	w.mu.Unlock()
	h.mu.Lock()
	wl := h.byKey[objKey(w.tenantID, w.name, "", w.name)]
	h.mu.Unlock()
	h.renameEntryNode(w, wl, want)
}

// renameEntryNode gives w's entry node wl the name want (mgmt's, without
// the prefix; "" = an older mgmt, nothing to do).
func (h *Host) renameEntryNode(w *workload, wl *object, want string) {
	if want == "" || wl == nil {
		return
	}
	hn := h.prefixedHostname(want)
	h.mu.Lock()
	old, ch := wl.Hostname, wl.readyCh
	t := h.tenants[wl.TenantID]
	h.mu.Unlock()
	if hn == old || t == nil {
		return
	}
	ctx, cancel := context.WithTimeout(h.ctx, entryRenameTimeout)
	defer cancel()
	if ch != nil {
		select {
		case <-ch:
		case <-ctx.Done():
			h.log.Warn("entry node rename skipped: the node is not ready", "workload", w.name, "object", wl.ID, "from", old, "to", hn)
			return
		}
	}
	h.mu.Lock()
	ready := wl.Status == statusReady && wl.Hostname == old
	h.mu.Unlock()
	no := t.reg.Get(wl.NetdID)
	if !ready || no == nil {
		return // killed, failed, or renamed by a concurrent call
	}
	dns, err := no.SetHostname(ctx, hn)
	if label, _, _ := strings.Cut(dns, "."); err != nil || label != hn {
		h.log.Warn("entry node rename refused; keeping its name", "workload", w.name, "object", wl.ID, "from", old, "to", hn, "got", dns, "err", err)
		rctx, rcancel := context.WithTimeout(h.ctx, 10*time.Second)
		if d, err := no.SetHostname(rctx, old); err == nil {
			dns = d
		}
		rcancel()
		hn = old
	}
	info := no.Info()
	if dns == "" {
		dns = info.DNSName
	}
	h.mu.Lock()
	wl.Hostname, wl.MagicDNS = hn, strings.TrimSuffix(dns, ".")
	magicDNS := wl.MagicDNS
	h.mu.Unlock()
	h.saveObjects()
	req := mgmtapi.ReadyRequest{NodeID: info.NodeID, StableNodeID: info.NodeID, MagicDNS: magicDNS, Epoch: w.epochNow()}
	rctx, rcancel := context.WithTimeout(h.ctx, 15*time.Second)
	defer rcancel()
	if err := h.mgmt.Ready(rctx, wl.ID, req); err != nil {
		h.log.Warn("entry node renamed; mgmt ready report failed", "workload", w.name, "object", wl.ID, "err", err)
		return
	}
	if hn != old {
		h.log.Info("entry node renamed", "workload", w.name, "object", wl.ID, "from", old, "to", hn, "magicDNS", magicDNS)
	}
}
