package hostd

import (
	"context"
	"net"
	"net/http"

	"github.com/rosskukulinski/tailworks/netd"
)

// nodeTransport is a Node app's transport. Its ingress proxy (nodeIngress)
// passes the app's answers on to callers, so it reads at most
// netd.UpstreamHeaderMax of an answer's headers, as netd's proxy to
// workerd does (#1115). inst.direct is a copy with the runtime's tighter
// bound (boundHeaders, instadmin.go).
func nodeTransport(dial func(ctx context.Context, network, addr string) (net.Conn, error)) *http.Transport {
	return &http.Transport{
		DialContext:            dial,
		MaxIdleConnsPerHost:    64,
		IdleConnTimeout:        nodeUpstreamIdleTimeout, // upstream_idle.go
		MaxResponseHeaderBytes: netd.UpstreamHeaderMax,  // netd/upstream_headers.go
	}
}
