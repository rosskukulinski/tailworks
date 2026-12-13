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
// host's network, or a tailnet address that is not mgmt's own node, over
// mgmt's node. Everything else is refused before any connection is made,
// on the address actually dialled: a name is resolved here, every answer
// is checked, the whole name is refused if one answer is, and only the
// checked addresses are dialled (the dialer's Control checks the connect
// address once more). A tailnet name is resolved by the node's own
// resolver (Config.TailnetResolve): tsnet's dial would otherwise fall back
// to the host's resolver and dial the answer on the host's network.
// Redirects are never followed. The classes refused on the host's network
// are netd's (netd/publicip, the SSRF guard of B11: one classifier, so the
// two guards can't disagree) plus this machine's own addresses.
//
// An operator who runs a notifier on the LAN re-enables those networks
// with tw-mgmt -webhook-allow (tw up --webhook-allow), a list of CIDRs.
// It applies to the host's network only: mgmt's own tailnet addresses are
// never a webhook target.
//
// What a tenant learns from a failure is one of three things: refused by
// policy, unreachable, or the webhook's HTTP status. The transport's
// error (an address, a DNS or TLS error) goes to mgmt's log for the
// operator.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"

	"github.com/rosskukulinski/tailworks/netd/publicip"
)

// webhookRefused is what a tenant sees for a destination the policy
// refuses: one message for every class, so the result says nothing about
// what the name resolved to.
const webhookRefused = "refused by policy: the webhook's address is not allowed (loopback, a private, link-local or tailnet network, or this machine's own address); an operator can allow a network with tw up --webhook-allow <cidr> (tw-mgmt -webhook-allow)"

// webhookUnreachable is what a tenant sees for any failure to get an HTTP
// response (DNS, connect, TLS, timeout): the detail goes to mgmt's log.
const webhookUnreachable = "unreachable"

// errWebhookRefused marks a policy refusal (errors.Is).
var errWebhookRefused = errors.New("webhook destination refused by policy")

// webhookRefusal is errWebhookRefused with the reason, for the log.
func webhookRefusal(addr netip.Addr, why string) error {
	return fmt.Errorf("%w: %s is %s", errWebhookRefused, addr, why)
}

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
	tailnetIPs    []netip.Addr                                                      // Config.TailnetIPs: mgmt's own node, never a target
	tailnetDial   func(ctx context.Context, network, addr string) (net.Conn, error) // Config.TailnetDial
	tailnetLookup func(ctx context.Context, host string) ([]netip.Addr, error)      // Config.TailnetResolve
	lookup        func(ctx context.Context, host string) ([]netip.Addr, error)      // the host's resolver
	hostAddrs     func() []netip.Addr                                               // this machine's interface addresses, read at each check
}

func newWebhookDialer(cfg Config) *webhookDialer {
	d := &webhookDialer{
		allow:         cfg.WebhookAllow,
		tailnetDial:   cfg.TailnetDial,
		tailnetLookup: cfg.TailnetResolve,
		hostAddrs:     publicip.InterfaceAddrs,
		lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
	}
	for _, a := range cfg.TailnetIPs {
		d.tailnetIPs = append(d.tailnetIPs, canonAddr(a))
	}
	return d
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
	tailnet := onTailnet(host) && d.tailnetDial != nil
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
		a = canonAddr(a)
		addrs[i] = a
		var why string
		if tailnet {
			why = d.tailnetBlocked(a)
		} else {
			why = d.hostBlocked(a)
		}
		if why != "" {
			return nil, webhookRefusal(a, why)
		}
	}
	dialer := d.tailnetDial
	if !tailnet {
		dialer = (&net.Dialer{Control: d.control}).DialContext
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

// tailnetBlocked returns why a may not be dialled through mgmt's node:
// only a tailnet address, and not mgmt's own. The allowlist doesn't apply.
func (d *webhookDialer) tailnetBlocked(a netip.Addr) string {
	switch {
	case !isTailnetAddr(a):
		return "not a tailnet address (a tailnet name must resolve to one)"
	case d.isOwnTailnetIP(a):
		return "mgmt's own tailnet address"
	}
	return ""
}

// hostBlocked returns why a may not be dialled from the host's network:
// netd's classes (publicip.Blocked) and this machine's own addresses,
// unless the operator allowed the network; mgmt's own tailnet addresses
// whatever the allowlist says.
func (d *webhookDialer) hostBlocked(a netip.Addr) string {
	if d.isOwnTailnetIP(a) {
		return "mgmt's own tailnet address"
	}
	why := publicip.Blocked(a)
	if why == "" {
		for _, h := range d.hostAddrs() {
			if canonAddr(h) == a {
				why = "an address of this machine"
				break
			}
		}
	}
	if why == "" {
		return ""
	}
	for _, p := range d.allow {
		if p.Contains(a) {
			return ""
		}
	}
	return why
}

func (d *webhookDialer) isOwnTailnetIP(a netip.Addr) bool {
	for _, ip := range d.tailnetIPs {
		if ip == a {
			return true
		}
	}
	return false
}

// control checks the address the host-network dialer is about to connect
// to, in case it isn't the one dial checked.
func (d *webhookDialer) control(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	a := canonAddr(ap.Addr())
	if why := d.hostBlocked(a); why != "" {
		return webhookRefusal(a, why)
	}
	return nil
}
