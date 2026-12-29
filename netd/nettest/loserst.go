package nettest

import (
	"context"
	"net/netip"
	"sync/atomic"
	"time"

	"tailscale.com/net/packet"
	"tailscale.com/net/tstun"
	"tailscale.com/types/ipproto"
	"tailscale.com/wgengine/filter"
)

// WarmPath opens and closes one TCP connection to addr, so the next one
// finds the WireGuard session to that node up. A test that needs a flow to
// retransmit within seconds calls it before it opens the flow: a first
// handshake the peer dropped (it didn't know n yet) is retried after 5 s,
// and a SYN that waited for it gives its connection a 5 s round-trip
// estimate, so its first retransmission comes about 17 s after the loss
// (#1193).
func (n *Node) WarmPath(ctx context.Context, addr string) error {
	c, err := n.Dial(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return c.Close()
}

// LoseRSTs makes n drop every TCP RST it receives from src for d, counted
// from the first one: a reset whose RST left late (a loaded host) or was
// lost on the way (#1101). It returns how many it has dropped so far. The
// caller's next segment after d draws the RST that gets through: with a full
// congestion window that is a retransmission, so call WarmPath first.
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
