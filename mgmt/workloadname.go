package mgmt

import (
	"context"
	"slices"

	"github.com/rosskukulinski/tailworks/internal/features"
)

// Stable workload node names (issue #714, ADR-006 amendment 2026-12-09).
//
// A workload's entry node (namespace "_workload", its default export) is
// named after the workload, t.Name(workload), so a sibling can address it
// as tw-<workload> (the host adds its -hostname-prefix), as on Cloudflare,
// where a Worker's identity is its name. Per-object nodes keep their
// ID-derived names (ADR-006). The entry node falls back to its ID-derived
// name, t.Name(objectID), when:
//
//   - the workload declares public routes: its public node already has
//     t.Name(workload), the public URL (ADR-029 D2), and keeps it;
//   - the name is one of tailworks' own (entryReservedName);
//   - the host serving it predates the rename (it doesn't advertise
//     features.WorkloadNodeName): such a host never renames a node, so
//     mgmt doesn't hand it a name it can't move off again.
//
// The object ID is deterministic, so the entry node is the same object
// across redeploys. A live entry node whose name is out of date (one from
// before this change, or one whose workload added or removed public
// routes) is renamed in place at the next deploy: mgmt updates the row
// (syncEntryNodeName) and the host renames the node from the assignment
// (Assignment.WorkloadHostname, hostd/entryname.go). After `tw undeploy`
// or `tw down --purge` the next deploy deletes the old devices before the
// new node registers (redeploy.go, Purge), so the name comes back without
// a "-1".

// entryReservedName reports whether workload's entry node name would be
// one of tailworks' own nodes' (publicReservedName), bare or behind the
// default host prefix "tw-".
func entryReservedName(name string) bool {
	return publicReservedName(name) || publicReservedName("tw-"+name)
}

// entryNodeName is the node name (without the host's prefix) of
// workload's entry node in t. public: the workload declares public
// routes; renames: the host serving it can rename the node.
func (m *Mgmt) entryNodeName(t Tenant, workload string, public, renames bool) string {
	if n := t.Name(workload); renames && !public && !entryReservedName(n) {
		return n
	}
	return t.Name(m.objectID(t.ID, workload, WorkloadNamespace, workload))
}

// hostRenamesEntry reports whether hostID advertises
// features.WorkloadNodeName. No host (an in-process caller) can.
func (m *Mgmt) hostRenamesEntry(ctx context.Context, hostID string) bool {
	if hostID == "" {
		return true
	}
	h, err := m.store.GetHost(ctx, hostID)
	return err == nil && slices.Contains(h.Features, features.WorkloadNodeName)
}

// syncEntryNodeName gives the live entry node of d's workload the name it
// should have under d (Deploy calls it once d is recorded). The host
// renames the node itself when it applies the assignment.
func (m *Mgmt) syncEntryNodeName(ctx context.Context, t Tenant, d Deployment) {
	if !m.hostRenamesEntry(ctx, d.HostID) {
		return
	}
	o, err := m.store.GetObjectByName(ctx, t.ID, d.Workload, WorkloadNamespace, d.Workload)
	if err != nil || !o.Live() {
		return // none yet: CreateObject names it
	}
	want := m.entryNodeName(t, d.Workload, d.Public != nil, true)
	if o.Hostname == want {
		return
	}
	if want == t.Name(d.Workload) {
		// The workload's public node had this name (its routes were just
		// removed and it was killed): its device goes first, so the
		// renamed entry node doesn't come up as <name>-1.
		if p, err := m.store.GetObjectByName(ctx, t.ID, d.Workload, PublicNamespace, d.Workload); err == nil {
			if p.Live() {
				m.log.Warn("entry node keeps its name: the workload's public node is still live", "workload", d.Workload, "object", o.ID)
				return
			}
			m.deletePublicDeviceNow(ctx, p)
		}
	}
	if _, err := m.store.UpdateObject(ctx, o.ID, nil, func(x *Object) error {
		if x.Live() {
			x.Hostname = want
		}
		return nil
	}); err != nil {
		m.log.Warn("entry node rename not recorded", "workload", d.Workload, "object", o.ID, "err", err)
		return
	}
	m.log.Info("entry node renamed", "workload", d.Workload, "object", o.ID, "from", o.Hostname, "to", want)
}

// deletePublicDeviceNow runs a killed public node's pending device delete
// now instead of after the tombstone window (as releaseUndeployedNames
// does; any replica may hold the timer, the claim is in the store). The
// killed row stays: a deploy that declares public routes again purges it.
func (m *Mgmt) deletePublicDeviceNow(ctx context.Context, p Object) {
	if p.DeviceDeleteAt <= 0 {
		return
	}
	m.mu.Lock()
	pd := m.pending[p.ID]
	delete(m.pending, p.ID)
	m.mu.Unlock()
	if pd != nil {
		pd.timer.Stop()
	}
	if _, err := m.deleteDeviceClaimed(ctx, p, true); err != nil {
		m.log.Warn("entry node rename: device delete of the old public node failed", "object", p.ID, "err", err)
	}
}
