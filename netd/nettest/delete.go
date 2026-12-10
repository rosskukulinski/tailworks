package nettest

import (
	"strings"

	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
)

// DeleteNode stands in for the Tailscale API's device delete (issue #722).
// testcontrol can't remove a node, so a deleted one stays in every peer's
// netmap; DeleteNode renames it out of MagicDNS instead, so a node created
// again under the same hostname is the only peer with that name. The
// deleted node also stops following its hostname, until it makes a map
// request after the delete (as a node that registers again would).
// It reports whether control knows the node.
func (c *Control) DeleteNode(id tailcfg.StableNodeID) bool {
	c.delMu.Lock()
	defer c.delMu.Unlock()
	for _, n := range c.Server.AllNodes() {
		if n.StableID != id {
			continue
		}
		if c.deleted == nil {
			c.deleted = map[tailcfg.StableNodeID]uint64{}
		}
		c.deleted[id] = c.seq.Add(1)
		n.Name = deletedName(id)
		c.Server.UpdateNode(n)
		return true
	}
	return false
}

// deletedName is the MagicDNS name DeleteNode gives a deleted node: one no
// hostname maps to.
func deletedName(id tailcfg.StableNodeID) string {
	return "deleted-" + strings.ToLower(string(id)) + "." + MagicDNSDomain + "."
}

// followHostname renames k's node after its hostname, as production
// control does (StartControl). seq orders the map request that triggered it
// against DeleteNode: a request from before the delete leaves the deleted
// node's name alone, and one after it revives the node.
func (c *Control) followHostname(k key.NodePublic, seq uint64) {
	c.delMu.Lock()
	defer c.delMu.Unlock()
	n := c.Server.Node(k)
	if n == nil || !n.Hostinfo.Valid() || n.Hostinfo.Hostname() == "" {
		return
	}
	if del, ok := c.deleted[n.StableID]; ok {
		if seq < del {
			return
		}
		delete(c.deleted, n.StableID)
	}
	want := n.Hostinfo.Hostname() + "." + MagicDNSDomain + "."
	if n.Name != want {
		n.Name = want
		c.Server.UpdateNode(n)
	}
}
