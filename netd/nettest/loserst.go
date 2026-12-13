package nettest

import (
	"net/netip"
	"sync/atomic"
	"time"

	"tailscale.com/net/packet"
	"tailscale.com/net/tstun"
	"tailscale.com/types/ipproto"
	"tailscale.com/wgengine/filter"
)

// LoseRSTs makes n drop every TCP RST it receives from src for d, counted
// from the first one: a reset whose RST left late (a loaded host) or was
// lost on the way (#1101). It returns how many it has dropped so far.
//
// It hooks n's tstun inbound filter through tsnet's Sys, which is not a
// stable API: a tailscale.com bump that renames the hook fails to compile
// here.
func (n *Node) LoseRSTs(src netip.Addr, d time.Duration) (dropped func() int) {
	var first atomic.Int64 // UnixNano of the first RST from src; 0: none yet
	var count atomic.Int32
	hook := &n.Sys().Tun.Get().PostFilterPacketInboundFromWireGuardAppConnector
	prev := hook.Load()
	hook.Store(func(p *packet.Parsed, w *tstun.Wrapper) filter.Response {
		if p.IPProto == ipproto.TCP && p.TCPFlags&packet.TCPRst != 0 && p.Src.Addr() == src {
			now := time.Now().UnixNano()
			first.CompareAndSwap(0, now)
			if now-first.Load() < int64(d) {
				count.Add(1)
				return filter.DropSilently
			}
		}
		if prev != nil {
			return prev(p, w)
		}
		return filter.Accept
	})
	return func() int { return int(count.Load()) }
}
