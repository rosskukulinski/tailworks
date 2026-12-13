package netd

// Public (Funnel) clients and platform errors (#883).
//
// Everything a public request's upstream answers passes through pubWriter.
// A platform error there (hostd's ingress handler, UnixUpstream's
// ErrorHandler: a 5xx with a tw-error code) carries a detail written for
// the operator: the ingress socket path under the state directory (which
// on macOS names the operator's login), the workload's name, a stall
// reason. A tailnet caller may see it; an anonymous internet client must
// not. netd answers such a response with a fixed upstream_unavailable body
// and puts the detail in the host log instead. A tenant Worker's own 5xx
// (no tw-error) is the tenant's content and passes through unchanged.

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
)

// publicUpstreamDetail is all a public client learns about a platform
// error: nothing about this host.
const publicUpstreamDetail = "the service behind this address is not available right now; try again later"

// upstreamErrLogEvery bounds the host log while a workload is down: for
// one public node, the same error logs once per window (a different one
// at once), with the count of the lines it stands for.
const upstreamErrLogEvery = 10 * time.Second

// maxUpstreamErrBody bounds how much of a withheld body is kept for the log.
const maxUpstreamErrBody = 2048

// upstreamErrorCode returns the tw-error code of a platform error the
// upstream is answering with status c, or "" when the response may pass.
func upstreamErrorCode(h http.Header, c int) string {
	if c < 500 {
		return ""
	}
	return h.Get(HeaderError)
}

// replaceUpstreamError answers the client with the fixed body and swallows
// the upstream's. The headers the upstream set go with it: its framing
// (Content-Length) would not fit this body, and none of them is for the
// client.
func (w *pubWriter) replaceUpstreamError(code string, status int) {
	w.swallow, w.replaced, w.replacedStatus = true, code, status
	clear(w.ResponseWriter.Header())
	w.writeErr(newErr(CodeUpstreamUnavailable, publicUpstreamDetail))
}

// keepUpstreamError keeps (a bounded prefix of) the swallowed body for the log.
func (w *pubWriter) keepUpstreamError(b []byte) {
	if n := maxUpstreamErrBody - len(w.replacedBody); n > 0 {
		w.replacedBody = append(w.replacedBody, b[:min(n, len(b))]...)
	}
}

// upstreamErrDetail is the detail of a withheld body: its JSON detail (or
// message) when it has one, else the text itself.
func upstreamErrDetail(body []byte) string {
	var e struct{ Detail, Message string }
	if json.Unmarshal(body, &e) == nil {
		if e.Detail != "" {
			return e.Detail
		}
		if e.Message != "" {
			return e.Message
		}
	}
	return strings.TrimSpace(string(body))
}

// upstreamErrLog throttles one public node's lines about withheld errors.
type upstreamErrLog struct {
	mu  sync.Mutex
	key string    // code and detail last logged
	at  time.Time // when
	n   int       // withheld since then, not logged
}

// note reports whether to log this error now, and how many unlogged ones
// the line stands for.
func (l *upstreamErrLog) note(key string, now time.Time) (log bool, suppressed int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if key == l.key && now.Sub(l.at) < upstreamErrLogEvery {
		l.n++
		return false, 0
	}
	suppressed, l.key, l.at, l.n = l.n, key, now, 0
	return true, suppressed
}

// logReplacedUpstreamError puts the detail the client didn't get in the
// host log.
func (o *Object) logReplacedUpstreamError(pw *pubWriter, now time.Time) {
	detail := upstreamErrDetail(pw.replacedBody)
	ok, suppressed := o.pub.errLog.note(pw.replaced+" "+detail, now)
	if !ok {
		return
	}
	o.reg.log.Warn("public request: platform error withheld from the client, which got upstream_unavailable",
		"object", o.id, "code", pw.replaced, "status", pw.replacedStatus, "detail", detail, "suppressed", suppressed)
}
