package publicip

import (
	"net"
	"net/netip"
)

// InterfaceAddrs returns this host's own interface addresses (unmapped),
// or nil when they can't be read. Both egress paths refuse them, and both
// ask again rather than keeping a snapshot from start: netd on a timer and
// on link changes (netd/hostips.go), sbxnet on each check. So an address
// the host acquires later (an IPv6 temporary address, a DHCP renewal, a
// VPN coming up) is refused too, within seconds (#884).
func InterfaceAddrs() []netip.Addr {
	as, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	out := make([]netip.Addr, 0, len(as))
	for _, a := range as {
		if pn, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(pn.IP); ok {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out
}
