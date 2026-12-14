//go:build darwin || linux

package vm

import (
	"testing"

	"github.com/rosskukulinski/tailworks/guest/proto"
	"github.com/rosskukulinski/tailworks/netd/upstreamtest"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
)

// TestIngressProxyHeaderCap (#1115): a microVM's ingress proxy passes on
// an answer whose headers are netd.UpstreamHeaderMax long and answers one
// over it with upstream_unavailable, closing that connection. The answers
// come from the guest's ingress port on fakeGuest's stack, through the
// host's network stack, as a guest's workerd answers.
func TestIngressProxyHeaderCap(t *testing.T) {
	t.Parallel()
	v, st, _ := fakeGuest(t)
	ln, err := gonet.ListenTCP(st, tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4(guestIP.As4()), Port: proto.IngressPort}, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	m := &agent{vn: v}
	upstreamtest.CheckCap(t, upstreamtest.Serve(ln), m.ingressProxy())
}
