package netd

import (
	"net/http"
	"net/http/httputil"
)

// keptIdentityHeaders are the identity headers netd stamps itself once
// stripIdentityHeaders has removed the client's copies: the cf blob and the
// object ID on both listeners (serveIngress, servePublic), the client
// address on the public one (public.go CONTRACT step 3). X-Forwarded-* are
// KeepForwarded's.
var keptIdentityHeaders = []string{"CF-Connecting-IP", HeaderCF, HeaderObject}

// KeepIdentity copies netd's stamped identity headers from the inbound to
// the outbound request of a Rewrite-style httputil.ReverseProxy. The proxy
// deletes every header the client's Connection header names (RFC 7230
// §6.1) before Rewrite runs, and netd stamps these headers after the
// client's copies are stripped, so a client "Connection: x-tw-cf" (or
// x-tw-object, or CF-Connecting-IP) used to reach hostd without netd's
// value (#1031, FZ-13). Safe only behind netd, like KeepForwarded: pr.In
// never holds a client value for these names. A header netd did not set
// (CF-Connecting-IP on the tailnet path) stays absent.
func KeepIdentity(pr *httputil.ProxyRequest) {
	for _, k := range keptIdentityHeaders {
		if v := pr.In.Header.Values(k); len(v) > 0 {
			pr.Out.Header[http.CanonicalHeaderKey(k)] = append([]string(nil), v...)
		}
	}
}
