package netd

import (
	"context"
	"net"
	"strconv"

	"github.com/rosskukulinski/tailworks/netd/publicip"
)

// Raw TCP egress to the internet is opt-in per workload (ADR-052 amendment
// of 2026-12-13, issue #914). A fetch() to a public host is allowed by
// default (ADR-049); a raw socket to one (stock connect(), node:net,
// ctx.tailnet.connect(), a Node app's CONNECT to a port that isn't HTTP's)
// is refused with tcp_egress_unavailable unless the workload's
// tailworks.jsonc tailnet.egress.tcp asks for it. Tailnet destinations are
// not affected: a socket to a peer is the tailnet policy's business.
//
// The two paths share every other check (resolveEgress, internetRoute,
// the SSRF guard, the port policy, the flow cap). What tells them apart is
// the caller: hostd dials a socket with DialEgressTCP, which marks the
// context, and internetRoute asks tcpEgressPolicy before it lets the
// destination out. Nothing on the fetch() path sets the mark.

// CodeTCPEgressUnavailable (403) is a raw TCP socket to an internet
// destination from a workload whose tailnet.egress.tcp doesn't allow it.
const CodeTCPEgressUnavailable = "tcp_egress_unavailable"

// rawTCPKey marks a context as a raw TCP dial (DialEgressTCP).
type rawTCPKey struct{}

func withRawTCP(ctx context.Context) context.Context {
	return context.WithValue(ctx, rawTCPKey{}, true)
}

// isRawTCP reports whether ctx came from DialEgressTCP.
func isRawTCP(ctx context.Context) bool {
	v, _ := ctx.Value(rawTCPKey{}).(bool)
	return v
}

// DialEgressTCP is DialEgress for a raw TCP socket: the same ADR-019
// policy, and on the internet path also the workload's tailnet.egress.tcp
// (tcp_egress_unavailable when it doesn't allow the destination). hostd
// uses it for connect() tunnels (hostd/connect.go) and for a Node app's
// CONNECT to a port that isn't HTTP's (hostd/egressdeny.go); DialEgress
// stays the HTTP(S) path (a Node app's CONNECT host:443 is its fetch()).
func (r *Registry) DialEgressTCP(ctx context.Context, id, hostport string) (net.Conn, error) {
	return r.DialEgress(withRawTCP(ctx), id, hostport)
}

// tcpEgressPolicy decides whether a raw TCP socket (isRawTCP) may go to
// (host, port), an internet destination the rest of the policy already
// allows. It returns a code and detail, or "" to allow: "" at once for a
// fetch(), and for a socket when pol.TCP is set and pol.TCPAllow is nil
// or has an entry covering host:port (an entry that names a port covers
// that port only, as in tailnet.egress.internet). The port policy's
// override stays tailnet.egress.internet's: a tcp entry doesn't open
// port 25.
func tcpEgressPolicy(ctx context.Context, host string, port uint16, pol InternetPolicy) (code, detail string) {
	if !isRawTCP(ctx) {
		return "", ""
	}
	dst := net.JoinHostPort(host, strconv.Itoa(int(port)))
	if !pol.TCP {
		return CodeTCPEgressUnavailable, dst + " is an internet destination, and raw TCP sockets to the internet (connect(), node:net, ctx.tailnet.connect()) are off for this workload by default; fetch() is not affected. " +
			"To allow them, set tailnet.egress.tcp in tailworks.jsonc (true, or a list of destinations such as [\"" + dst + "\"]) and redeploy, or put a gateway for the service on your tailnet: " + RecipeInternetAPI
	}
	if pol.TCPAllow != nil && !publicip.ParseAllowlist(pol.TCPAllow).AllowsPort(host, port) {
		return CodeTCPEgressUnavailable, dst + " is not on this workload's tailnet.egress.tcp list (an entry that names a port covers that port only). " +
			"Add it (\"" + dst + "\") and redeploy, or put a gateway for the service on your tailnet: " + RecipeInternetAPI
	}
	return "", ""
}
