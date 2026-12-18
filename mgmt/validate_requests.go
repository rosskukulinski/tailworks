package mgmt

// Request validation against the spec, in the serving path (issues #970
// and #1045). Every /v1 operation gets it as the generated server's
// middleware: after TailnetHandler (401), roleGate (403, tenant scope, the
// host identity gate) and the generated parameter binding (its own 400),
// and before the handler. So an unauthenticated or unauthorized caller
// learns nothing from validation, and no handler sees a request outside
// its operation's parameters and body schema. The hand-written /mcp
// handler calls validateSpec itself, after its own gates (mcp.go).
//
// A violation is the typed 400 bad_request whose message names the
// parameter or the body path (v1.DescribeRequestError). The OCI registry
// (/v2) is an external spec and enforces its own; the admin UI (/ui) is
// not an API.

import (
	"errors"
	"net/http"

	v1 "github.com/rosskukulinski/tailworks/mgmt/api/v1"
)

// specBodyLimit caps what the validator reads of a request body: readJSON's
// limit (limits.md#mgmt-body), which every JSON handler applies anyway. The
// host role's tighter caps (roleGate) are already on the body and compose.
const specBodyLimit = 64 << 20

// specBodyExempt lists operations whose request body the validator does
// not read or check (their parameters still are), with the reason. A JSON
// body left out here is a schema the handler alone enforces, which is the
// gap this file closes, so the list is bodies that are not JSON and the one
// hot path where the check costs more than the handler should bear
// (BenchmarkSpecValidation; the spec's Validation convention names them,
// and FuzzV1Spec does not count a body-only violation on them as a miss).
var specBodyExempt = map[string]string{
	"AppendStoreJournal": "the stores' write path, one or more entries of up to 2 MiB each as base64: validating a 1 MiB append costs about 3 ms (a second JSON decode of the body and the base64 check), a third of the handler's time (Apple M5 Pro); the handler enforces the body's own limits (1 to 128 entries, `after` ≥ 0, 2 MiB per entry, 4 MiB per append, a 1024-byte ckey, a kv entry's kvwire encoding), and unknown fields are ignored as before",
	"PutReleaseArtifact": "raw bytes (application/octet-stream, up to maxArtifactBytes); the schema is `string, format: binary`, nothing to check, and the handler streams them to disk",
}

// The heartbeat (ReportHostStatus, every host every few seconds) is not
// exempt: checking its body costs about 5 µs, which is 5 percent of the
// whole request against an in-process SQLite store (BenchmarkSpecValidation)
// and 0.1 percent against Postgres, where the request takes milliseconds.

// specValidator is the process's validator (the spec is embedded). The
// spec not loading is a build defect, as for OperationRoles in Handler.
func specValidator() *v1.RequestValidator {
	v, err := v1.SharedRequestValidator()
	if err != nil {
		panic("mgmt: embedded spec: " + err.Error())
	}
	return v
}

// specMiddleware is the generated server's middleware: it runs inside the
// mux (r.Pattern and r.PathValue are set), once the role gate has admitted
// the caller and the parameters are bound, and refuses the request before
// the handler when the spec does.
func (s *Server) specMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.validateSpec(w, r, r.Pattern) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// validateSpec checks r against the operation the spec registers under
// pattern ("METHOD /path"). It answers the request and returns false when
// the request is refused: 400 bad_request for a violation, 500 internal
// for a pattern the spec does not have (every generated route is in the
// spec by construction, so that is a defect, and it fails closed).
func (s *Server) validateSpec(w http.ResponseWriter, r *http.Request, pattern string) bool {
	if s.specValidationOff { // benchmarks and tests only
		return true
	}
	val := specValidator()
	route := val.Route(pattern)
	if route == nil {
		writeErr(w, r, errf(500, "internal", "%s is served but not an operation of the embedded spec (api/openapi.yaml)", pattern))
		return false
	}
	_, exempt := specBodyExempt[route.OperationID]
	if !exempt && route.HasBody && r.Body != nil && r.Body != http.NoBody {
		r.Body = http.MaxBytesReader(w, r.Body, specBodyLimit)
	}
	err := val.Validate(r, route, exempt)
	if err == nil {
		return true
	}
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		writeErr(w, r, errf(400, "bad_request", "request body exceeds %d bytes", mbe.Limit)) // as readJSON
		return false
	}
	writeErr(w, r, errf(400, "bad_request", "%s", v1.DescribeRequestError(err)))
	return false
}
