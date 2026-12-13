package mgmtd

// mgmt's node's side of webhook delivery to tailnet names and addresses
// (mgmt/webhook_dial.go, issue #878): the node's resolver, its own
// addresses, and a dial through the node only.
//
// tsnet.Server.Dial (Config.TailnetDial, for pushes to hosts) is not used
// for webhooks, because it leaves the tailnet: a name MagicDNS doesn't
// know is resolved by the system resolver, and an address that is no peer
// of the node is dialled on the host's network (tsdial's dialOneUser), so
// http://printer/ would reach the LAN, and a 100.x address that is no
// peer the CGNAT network or this machine's own Tailscale client, which
// would carry the webhook as this machine. So mgmt resolves a tailnet name
// first, through the node's own resolver (the LocalAPI's dns-query:
// MagicDNS, Tailscale Services included), checks every answer (a tailnet
// address, not mgmt's own node), and dials the checked address through
// the node's netstack, which has no way out but WireGuard.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"

	"github.com/rosskukulinski/tailworks/mgmt"
	"golang.org/x/net/dns/dnsmessage"
	"tailscale.com/client/local"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/tailcfg/nodecap"
	"tailscale.com/tsnet"
)

// setWebhookTailnet sets c's hooks for webhooks to tailnet names and
// addresses: TailnetDNSSuffix (suffix, the node's MagicDNS suffix),
// TailnetResolve, TailnetSelf and TailnetOnlyDial.
func setWebhookTailnet(c *mgmt.Config, ts *tsnet.Server, suffix string) error {
	lc, err := ts.LocalClient()
	if err != nil {
		return err
	}
	c.TailnetDNSSuffix = suffix
	c.TailnetResolve = tailnetResolver(lc, suffix)
	c.TailnetSelf = tailnetSelf(lc)
	c.TailnetOnlyDial = tailnetOnlyDial(ts)
	return nil
}

// tailnetResolver is mgmt.Config.TailnetResolve over the node's LocalAPI:
// the A and AAAA answers of the node's resolver. A one-label name gets the
// tailnet's MagicDNS suffix.
func tailnetResolver(lc *local.Client, suffix string) func(ctx context.Context, host string) ([]netip.Addr, error) {
	return func(ctx context.Context, host string) ([]netip.Addr, error) {
		name := strings.TrimSuffix(strings.ToLower(host), ".")
		if !strings.Contains(name, ".") && suffix != "" {
			name += "." + strings.Trim(strings.ToLower(suffix), ".")
		}
		var out []netip.Addr
		var errs []error
		for _, qt := range []string{"A", "AAAA"} {
			msg, _, err := lc.QueryDNS(ctx, name+".", qt)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			as, err := dnsAnswers(msg)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			out = append(out, as...)
		}
		if len(out) == 0 {
			if len(errs) > 0 {
				return nil, errors.Join(errs...)
			}
			return nil, fmt.Errorf("%s: no address on the tailnet", name)
		}
		return out, nil
	}
}

// dnsAnswers returns the A and AAAA records in the answer section of a
// DNS response.
func dnsAnswers(msg []byte) ([]netip.Addr, error) {
	var p dnsmessage.Parser
	if _, err := p.Start(msg); err != nil {
		return nil, err
	}
	if err := p.SkipAllQuestions(); err != nil {
		return nil, err
	}
	var out []netip.Addr
	for {
		h, err := p.AnswerHeader()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		switch h.Type {
		case dnsmessage.TypeA:
			r, err := p.AResource()
			if err != nil {
				return nil, err
			}
			out = append(out, netip.AddrFrom4(r.A))
		case dnsmessage.TypeAAAA:
			r, err := p.AAAAResource()
			if err != nil {
				return nil, err
			}
			out = append(out, netip.AddrFrom16(r.AAAA))
		default:
			if err := p.SkipAnswer(); err != nil {
				return nil, err
			}
		}
	}
}

// tailnetSelf is mgmt.Config.TailnetSelf: what the node's netstack takes
// as its own and delivers to mgmt's listeners (tsnet's
// UpdateNetstackIPs), read from the node's status at each call (a
// Service's VIP can be assigned after mgmt starts).
func tailnetSelf(lc *local.Client) func(ctx context.Context) ([]netip.Prefix, error) {
	return func(ctx context.Context) ([]netip.Prefix, error) {
		st, err := lc.StatusWithoutPeers(ctx)
		if err != nil {
			return nil, err
		}
		return selfPrefixes(st), nil
	}
}

// selfPrefixes are the node's addresses, its AllowedIPs, and the VIPs of
// the Tailscale Services it hosts (the service-host capability: a
// replica's svc:… VIP, H12).
func selfPrefixes(st *ipnstate.Status) []netip.Prefix {
	var out []netip.Prefix
	add := func(a netip.Addr) { out = append(out, netip.PrefixFrom(a, a.BitLen())) }
	for _, a := range st.TailscaleIPs {
		add(a)
	}
	if st.Self == nil {
		return out
	}
	for _, a := range st.Self.TailscaleIPs {
		add(a)
	}
	if st.Self.AllowedIPs != nil {
		out = append(out, st.Self.AllowedIPs.AsSlice()...)
	}
	// A malformed value is ignored, as the netstack ignores it.
	svcs, _ := tailcfg.UnmarshalNodeCapJSON[tailcfg.ServiceIPMappings](st.Self.CapMap, nodecap.ServiceHost)
	for _, m := range svcs {
		for _, as := range m {
			for _, a := range as {
				add(a)
			}
		}
	}
	return out
}

// tailnetOnlyDial is mgmt.Config.TailnetOnlyDial: a TCP connection to
// addr, an IP:port mgmt has resolved and checked, through the node's
// netstack. An address no peer answers for times out; it never reaches
// the host's network.
func tailnetOnlyDial(ts *tsnet.Server) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		switch network {
		case "tcp", "tcp4", "tcp6":
		default:
			return nil, fmt.Errorf("tailnet-only dial: network %q is not supported", network)
		}
		ap, err := netip.ParseAddrPort(addr)
		if err != nil {
			return nil, fmt.Errorf("tailnet-only dial: %w", err) // names are resolved and checked first
		}
		sys := ts.Sys()
		if sys == nil {
			return nil, errors.New("tailnet-only dial: the node is not started")
		}
		d, ok := sys.Dialer.GetOK()
		if !ok || d.NetstackDialTCP == nil {
			return nil, errors.New("tailnet-only dial: the node's netstack is not running")
		}
		return d.NetstackDialTCP(ctx, ap)
	}
}
