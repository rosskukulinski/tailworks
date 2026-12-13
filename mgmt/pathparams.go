package mgmt

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// The gates run before the generated parameter binding: roleGate calls
// mux.Handler, which resolves the pattern without serving, so a gate that
// needs a path parameter (a host's own /v1/hosts/{id}, a tenant admin's
// /v1/tenants/{id}) reads it itself. It must read the segment the mux will
// bind, or the gate and the handler disagree about which resource the
// request names. http.ServeMux matches the escaped path, where an encoded
// "/" stays inside its segment, and unescapes each wildcard's segment on
// its own; r.URL.Path is the whole path decoded, where "h1%2Fx" has become
// two segments. Both gates read through pathParam (#880).

// pathParam is the value the mux binds to {name} in pattern (a "METHOD
// /path" key, as OperationRoles returns them) for r: the escaped request
// path's segment at the wildcard's position, unescaped. ok is false when
// pattern has no such wildcard or the path has no segment there, which
// can't happen for a pattern the mux resolved for r.
func pathParam(r *http.Request, pattern, name string) (value string, ok bool) {
	pat := pattern
	if _, after, found := strings.Cut(pattern, " "); found {
		pat = after
	}
	i := slices.Index(strings.Split(strings.TrimPrefix(pat, "/"), "/"), "{"+name+"}")
	if i < 0 {
		return "", false
	}
	segs := strings.Split(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	if i >= len(segs) {
		return "", false
	}
	v, err := url.PathUnescape(segs[i])
	if err != nil {
		return segs[i], true // as the mux: a segment that won't unescape is bound as is
	}
	return v, true
}
