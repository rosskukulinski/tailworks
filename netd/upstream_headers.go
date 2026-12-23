package netd

import "strings"

// UpstreamHeaderMax bounds the headers of an app's answer that the
// platform reads before it passes the answer on: the status line, the
// header lines and the blank line after them, as
// http.Transport.MaxResponseHeaderBytes counts them (#1115). Every proxy
// that carries a tenant app's answers to its callers sets it: UnixUpstream
// (workerd), a microVM's ingress proxy (hostd/vm), a Node app's ingress
// transport (hostd's nodeTransport) and a container's port proxy (hostd's
// servePort).
//
// net/http's default is 10 MiB, held per request in flight, and tailnet
// ingress doesn't bound the requests in flight. So a tenant that called
// its own app in parallel could make hostd, which serves every tenant on
// the host, hold 10 MiB per request it kept open. 1 MiB is what an
// object's tailnet ingress accepts of a request's headers (Go's
// http.DefaultMaxHeaderBytes).
//
// An answer over it is a failed call, never a truncated one: net/http
// stops reading at the cap and closes the connection, and the proxy
// answers upstream_unavailable with net/http's error, which names the
// cap. A 1xx interim answer is counted on its own: the proxy passes it on
// to the caller, and net/http starts counting again after it.
//
// A Worker's fetch() has the same cap the other way round (#1122): each
// object's egress transport sets it on the answers of the servers the
// tenant fetches from, on the tailnet and on the internet. The Worker gets
// dial_failed (502) for an answer over it, with net/http's error, which
// names the cap.
const UpstreamHeaderMax = 1 << 20

// UpstreamHeadersOver reports whether err, from a transport, is net/http's
// refusal of an answer whose headers are over its MaxResponseHeaderBytes,
// for a proxy that answers other transport errors differently (a
// container's port: not_listening). net/http has no sentinel error for
// it, only this text (net/http/transport.go, persistConn.readLoop), which
// the proxies' tests pin.
func UpstreamHeadersOver(err error) bool {
	return err != nil && strings.Contains(err.Error(), "server response headers exceeded")
}
