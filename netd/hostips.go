package netd

// The host's own addresses (#884). classify (egress.go) and internetBlocked
// (internet.go) refuse a destination that is an address of this host, so
// tenant code can't reach a service bound on it through either egress
// path. That set used to be read once, in New: an address the host
// acquired later (an IPv6 temporary address, a DHCP renewal, a VPN coming
// up) was dialable until restart. It is now re-read every
// HostIPsRefreshEvery and on each change the link monitor reports.

import (
	"fmt"
	"net/netip"
	"time"

	"github.com/rosskukulinski/tailworks/netd/publicip"
	"tailscale.com/net/netmon"
	"tailscale.com/util/eventbus"
)

// HostIPsRefreshEvery is how often the host's own addresses are re-read
// when the link monitor reports no change.
const HostIPsRefreshEvery = 30 * time.Second

// RefreshHostIPs re-reads the host's interface addresses, which egress
// always refuses (classify in egress.go, internetBlocked in internet.go).
// The registry calls it at start, every HostIPsRefreshEvery and on each
// network change.
func (r *Registry) RefreshHostIPs() {
	src := r.cfg.HostInterfaceAddrs
	if src == nil {
		src = publicip.InterfaceAddrs
	}
	m := map[netip.Addr]bool{}
	for _, a := range src() {
		m[a.Unmap()] = true
	}
	r.mu.Lock()
	r.hostIPs = m
	r.mu.Unlock()
}

// startHostIPsRefresh reads the host's addresses now and keeps them fresh
// until the registry closes: a ticker (HostIPsRefreshEvery) and, when the
// addresses come from the OS, a link monitor whose change callback
// refreshes at once. With an injected Config.HostInterfaceAddrs (tests)
// there is nothing of the OS to monitor, so the ticker alone runs.
func (r *Registry) startHostIPsRefresh() {
	r.RefreshHostIPs()
	go func() {
		stop := r.watchLinkChanges()
		defer stop()
		t := time.NewTicker(HostIPsRefreshEvery)
		defer t.Stop()
		for {
			select {
			case <-r.ctx.Done():
				return
			case <-t.C:
				r.RefreshHostIPs()
			}
		}
	}()
}

// watchLinkChanges starts a link monitor that refreshes the host's
// addresses on each network change, and returns what stops it. With an
// injected address source, or a monitor that can't start, only the ticker
// refreshes.
func (r *Registry) watchLinkChanges() (stop func()) {
	if r.cfg.HostInterfaceAddrs != nil {
		return func() {}
	}
	bus := eventbus.New()
	mon, err := netmon.New(bus, func(format string, args ...any) {
		r.log.Debug("netmon: " + fmt.Sprintf(format, args...))
	})
	if err != nil {
		bus.Close()
		r.log.Warn("link monitor unavailable; the host's own addresses are re-read on a timer only", "every", HostIPsRefreshEvery, "err", RedactError(err))
		return func() {}
	}
	mon.RegisterChangeCallback(func(*netmon.ChangeDelta) { r.RefreshHostIPs() })
	mon.Start()
	return func() {
		mon.Close()
		bus.Close()
	}
}
