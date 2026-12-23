package mgmt

// Webhook egress policy (issue #878; ADR-047 §5).
//
// A tenant admin chooses the webhook URL and mgmt dials it: over the mgmt
// machine's network, or through mgmt's own tailnet node for a tailnet
// name. Unchecked, that makes mgmt a proxy into places the tenant can't
// reach: the mgmt machine's own services (loopback, its interface
// addresses), its LAN (RFC 1918, ULA), cloud metadata (link-local), and
// mgmt's own API on its tailnet node, whose caller would then be mgmt
// itself. And POST …/notifications/test reports the outcome at once, so
// it would be a port scanner too.
//
// So by default a webhook reaches a public internet address, over the
// host's network, or a tailnet address that is not mgmt's own node,
// through mgmt's node. Everything else is refused before any connection
// is made, on the address actually dialled: a name is resolved here, every
// answer is checked, the whole name is refused if one answer is, and only
// the checked addresses are dialled. Redirects are never followed.
//
//   - The host's network: netd's classes (netd/publicip, the SSRF guard of
//     B11: one classifier, so the two guards can't disagree) and this
//     machine's own addresses are refused, and the dialer's Control checks
//     the connect address once more.
//   - The tailnet (a one-label name, *.ts.net, a name under the node's
//     MagicDNS suffix, Config.TailnetDNSSuffix, or a tailnet address): the
//     name is resolved by the node's own resolver (Config.TailnetResolve),
//     every answer must be a tailnet address, and the connection is made
//     through the node only (Config.TailnetOnlyDial). Not
//     tsnet.Server.Dial (Config.TailnetDial), which asks the host's
//     resolver for a name MagicDNS doesn't know and dials an address that
//     is no peer of the node on the host's network, where a 100.x address
//     is the CGNAT network or this machine's own Tailscale client. Refused
//     there too: this machine's own addresses (its own Tailscale
//     client's). A tailnet address is never dialled on the host's network
//     (a name outside the tailnet that resolves to one), allowlist or not.
//
// mgmt's own node (Config.TailnetSelf: its addresses and the VIPs of the
// Tailscale Services it hosts, which its netstack delivers to mgmt's own
// listeners with mgmt as the caller) is refused on both paths, and so is
// the Tailscale service address (100.100.100.100), which the dialling node
// (mgmt's, or this machine's Tailscale client) answers itself.
//
// An operator who runs a notifier on the LAN or on this machine re-enables
// those addresses with tw-mgmt -webhook-allow (tw up --webhook-allow), a
// list of CIDRs. It never opens mgmt's own node or the Tailscale service
// address, a tailnet name still has to resolve to tailnet addresses, and a
// tailnet address still goes through mgmt's node only.
//
// A refusal answers the tenant with one message (webhookRefused), whatever
// the name resolved to and whichever rule refused it; the address and the
// reason go to mgmt's log. For a destination the policy allows, the tenant
// sees what happened, as before: the transport's error or the webhook's
// HTTP status, and how long the test took. So a tenant admin can still
// probe the public internet and the tailnet peers mgmt's node reaches
// (THREAT-MODEL B10), but not the operator's own networks.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"syscall"

	"github.com/rosskukulinski/tailworks/netd/publicip"
)

// webhookRefused is what a tenant sees for a destination the policy
// refuses: one message for every class, so the result says nothing about
// what the name resolved to.
const webhookRefused = "refused by policy: the webhook's address is not allowed (loopback, a private, link-local or tailnet network, or this machine's own address); an operator can allow a network with tw up --webhook-allow <cidr> (tw-mgmt -webhook-allow)"

// errWebhookRefused marks a policy refusal (errors.Is).
var errWebhookRefused = errors.New("webhook destination refused by policy")

// webhookRefusal is errWebhookRefused with the reason, for the log.
func webhookRefusal(addr netip.Addr, why string) error {
	return fmt.Errorf("%w: %s is %s", errWebhookRefused, addr, why)
}

// tailscaleServiceIPs are the Tailscale service address (MagicDNS and the
// node's own services), which the dialling node answers itself.
var tailscaleServiceIPs = []netip.Addr{netip.MustParseAddr("100.100.100.100"), netip.MustParseAddr("fd7a:115c:a1e0::53")}

// ParseWebhookAllow parses tw-mgmt's -webhook-allow: CIDRs or single
// addresses, comma-separated ("192.168.1.0/24, 10.0.0.7"). Empty is none.
func ParseWebhookAllow(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		p, err := netip.ParsePrefix(f)
		if err != nil {
			a, err := netip.ParseAddr(f)
			if err != nil {
				return nil, fmt.Errorf("%q is not a CIDR (192.168.1.0/24) or an address", f)
			}
			a = canonAddr(a)
			p = netip.PrefixFrom(a, a.BitLen())
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// FormatWebhookAllow is ParseWebhookAllow's inverse ("" for none).
func FormatWebhookAllow(ps []netip.Prefix) string {
	s := make([]string, len(ps))
	for i, p := range ps {
		s[i] = p.String()
	}
	return strings.Join(s, ",")
}

// canonAddr is a for comparisons: IPv4 as IPv4, no zone.
func canonAddr(a netip.Addr) netip.Addr { return a.Unmap().WithZone("") }

// isTailnetAddr reports whether a is in Tailscale's address ranges.
func isTailnetAddr(a netip.Addr) bool {
	for _, p := range tailnetRanges {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// webhookDialer makes the connections for webhook delivery under the
// policy above. One per Mgmt, from Config; tests replace lookup and
// hostAddrs.
type webhookDialer struct {
	allow         []netip.Prefix                                                    // Config.WebhookAllow
	tailnetDial   func(ctx context.Context, network, addr string) (net.Conn, error) // Config.TailnetOnlyDial
	tailnetLookup func(ctx context.Context, host string) ([]netip.Addr, error)      // Config.TailnetResolve
	tailnetSelf   func(ctx context.Context) ([]netip.Prefix, error)                 // Config.TailnetSelf: mgmt's own node, never a target
	tailnetSuffix string                                                            // Config.TailnetDNSSuffix: lower case, no dots at the ends
	lookup        func(ctx context.Context, host string) ([]netip.Addr, error)      // the host's resolver
	hostAddrs     func() []netip.Addr                                               // this machine's interface addresses, read at each check
}

func newWebhookDialer(cfg Config) *webhookDialer {
	return &webhookDialer{
		allow:         cfg.WebhookAllow,
		tailnetDial:   cfg.TailnetOnlyDial,
		tailnetLookup: cfg.TailnetResolve,
		tailnetSelf:   cfg.TailnetSelf,
		tailnetSuffix: strings.Trim(strings.ToLower(cfg.TailnetDNSSuffix), "."),
		hostAddrs:     publicip.InterfaceAddrs,
		lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
	}
}

// client is the http.Client for one delivery: every connection goes
// through dial, and a redirect is reported as the response, not followed
// (so it can't lead to an address the policy would refuse).
func (d *webhookDialer) client() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext:         d.dial,
			Proxy:               nil,
			DisableKeepAlives:   true,
			TLSHandshakeTimeout: notifyTimeout,

			MaxResponseHeaderBytes: answerHeaderMax, // answer_headers.go (#1122)
		},
		Timeout:       notifyTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// dial connects to addr (the URL's host:port) for one delivery: it
// resolves the host (through the tailnet for a tailnet name), refuses the
// whole name if any answer is not allowed, and dials the checked addresses
// in turn. Policy refusals satisfy errors.Is(err, errWebhookRefused).
func (d *webhookDialer) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	tailnet := onTailnet(host, d.tailnetSuffix) && d.tailnetDial != nil
	var addrs []netip.Addr
	switch ip, perr := netip.ParseAddr(host); {
	case perr == nil:
		addrs = []netip.Addr{ip}
	case tailnet:
		if d.tailnetLookup == nil {
			return nil, fmt.Errorf("resolving %s: no tailnet resolver", host)
		}
		if addrs, err = d.tailnetLookup(ctx, host); err != nil {
			return nil, fmt.Errorf("resolving %s on the tailnet: %w", host, err)
		}
	default:
		if addrs, err = d.lookup(ctx, host); err != nil {
			return nil, err
		}
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("resolving %s: no addresses", host)
	}
	for i, a := range addrs {
		addrs[i] = canonAddr(a)
	}
	// mgmt's own node's addresses are tailnet addresses: a public webhook
	// doesn't wait on the node's LocalAPI.
	var own []netip.Prefix
	if slices.ContainsFunc(addrs, isTailnetAddr) {
		if own, err = d.ownNode(ctx); err != nil {
			return nil, err
		}
	}
	for _, a := range addrs {
		if why := d.blocked(a, tailnet, own); why != "" {
			return nil, webhookRefusal(a, why)
		}
	}
	dialer := d.tailnetDial
	if !tailnet {
		dialer = (&net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
			return d.control(address, own)
		}}).DialContext
	}
	var last error
	for _, a := range addrs {
		c, err := dialer(ctx, network, net.JoinHostPort(a.String(), port))
		if err == nil {
			return c, nil
		}
		last = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, last
}

// ownNode returns mgmt's own node's prefixes (Config.TailnetSelf), read
// at each delivery to a tailnet address: a Service's VIP can be assigned
// after mgmt starts. An error fails the delivery (unreachable) rather
// than skip the check.
func (d *webhookDialer) ownNode(ctx context.Context) ([]netip.Prefix, error) {
	if d.tailnetSelf == nil {
		return nil, nil
	}
	own, err := d.tailnetSelf(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading mgmt's own tailnet addresses: %w", err)
	}
	return own, nil
}

// blocked returns why a may not be dialled, through mgmt's node (tailnet)
// or on the host's network, or "" if it may. own is mgmt's own node.
func (d *webhookDialer) blocked(a netip.Addr, tailnet bool, own []netip.Prefix) string {
	// Never, whatever the allowlist says.
	if slices.ContainsFunc(own, func(p netip.Prefix) bool { return p.Contains(a) }) {
		return "mgmt's own tailnet node"
	}
	if slices.Contains(tailscaleServiceIPs, a) {
		return "the Tailscale service address, which the dialling node answers itself"
	}
	var why string
	switch {
	case tailnet && !isTailnetAddr(a):
		return "not a tailnet address (a tailnet name must resolve to one)"
	case !tailnet && d.tailnetDial != nil && isTailnetAddr(a):
		// A name that resolves to one: on the host's network this
		// machine's own Tailscale client would carry it, as the machine.
		return "a tailnet address on the host's network (tailnet addresses are reached through mgmt's node only)"
	case !tailnet:
		why = publicip.Blocked(a)
	}
	// Unless the operator allowed the network.
	if why == "" && slices.ContainsFunc(d.hostAddrs(), func(h netip.Addr) bool { return canonAddr(h) == a }) {
		why = "an address of this machine"
	}
	if why == "" || slices.ContainsFunc(d.allow, func(p netip.Prefix) bool { return p.Contains(a) }) {
		return ""
	}
	return why
}

// control checks the address the host-network dialer is about to connect
// to, in case it isn't the one dial checked.
func (d *webhookDialer) control(address string, own []netip.Prefix) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	a := canonAddr(ap.Addr())
	if why := d.blocked(a, false, own); why != "" {
		return webhookRefusal(a, why)
	}
	return nil
}
