package v1

// The request validator mgmt runs in its serving path (issues #970 and
// #1045). The generated server binds parameters as strings and each
// handler's typed decode used to be the whole check, so the spec's
// patterns, enums, bounds, `required` and `additionalProperties: false`
// were documentation. RequestValidator checks every request against its
// operation before the handler runs: mgmt installs it as the generated
// server's middleware (after the role gate and the parameter binding) and
// calls it from the hand-written /mcp handler (mgmt/validate_requests.go).
//
// The spec is embedded and immutable, so there is one validator per
// process (SharedRequestValidator) and each schema is compiled once
// (openapi3.JSONSchema2020Cache). Defaults are not written into the
// request: the handler sees the bytes the client sent.

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/rosskukulinski/tailworks/api"
)

// ServedSpec is the embedded spec minus the OCI registry (tag "registry",
// an external spec served by internal/registry): every operation mgmt
// serves itself, /v1 and /mcp. Servers are cleared as in Spec.
func ServedSpec() (*openapi3.T, error) {
	doc, err := openapi3.NewLoader().LoadFromData(api.OpenAPI)
	if err != nil {
		return nil, err
	}
	doc.Servers = nil
	dropTagged(doc, "registry")
	return doc, nil
}

// RequestValidator checks requests against the operations of ServedSpec.
type RequestValidator struct {
	doc    *openapi3.T
	cache  *openapi3.JSONSchema2020Cache
	opts   []openapi3.SchemaValidationOption
	routes map[string]*Route
}

// Route is one served operation, keyed by its http.ServeMux pattern.
type Route struct {
	// Pattern is "METHOD /path": the spec's path template, which is also
	// the pattern the generated server registers (http.Request.Pattern).
	Pattern     string
	OperationID string
	// Params are the path parameter names, in path order.
	Params []string
	// HasBody says the operation declares a request body.
	HasBody bool

	route *routers.Route
}

// NewRequestValidator builds a RequestValidator from the embedded spec.
// Most callers want SharedRequestValidator.
func NewRequestValidator() (*RequestValidator, error) {
	doc, err := ServedSpec()
	if err != nil {
		return nil, err
	}
	v := &RequestValidator{doc: doc, cache: &openapi3.JSONSchema2020Cache{}, routes: map[string]*Route{}}
	// The spec is OpenAPI 3.1, so kin-openapi validates with its JSON Schema
	// 2020-12 engine, whose messages carry neither the schema nor the
	// value (DisableSchemaErrorDetails is refused next to it). The 400
	// message is built by DescribeRequestError.
	v.opts = []openapi3.SchemaValidationOption{openapi3.WithJSONSchema2020Cache(v.cache)}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			rt := &Route{
				Pattern:     method + " " + path,
				OperationID: op.OperationID,
				HasBody:     op.RequestBody != nil && op.RequestBody.Value != nil && len(op.RequestBody.Value.Content) > 0,
				route:       &routers.Route{Spec: doc, Path: path, PathItem: item, Method: method, Operation: op},
			}
			for _, seg := range strings.Split(path, "/") {
				if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
					rt.Params = append(rt.Params, seg[1:len(seg)-1])
				}
			}
			v.routes[rt.Pattern] = rt
		}
	}
	return v, nil
}

var sharedRequestValidator = sync.OnceValues(NewRequestValidator)

// SharedRequestValidator returns the process's RequestValidator. The spec
// is embedded and never changes, so one validator (and one cache of
// compiled schemas) serves every Server in the process.
func SharedRequestValidator() (*RequestValidator, error) { return sharedRequestValidator() }

// Route returns the operation registered under pattern ("METHOD /path"),
// or nil.
func (v *RequestValidator) Route(pattern string) *Route { return v.routes[pattern] }

// Routes lists every served operation, sorted by pattern.
func (v *RequestValidator) Routes() []*Route {
	out := make([]*Route, 0, len(v.routes))
	for _, rt := range v.routes {
		out = append(out, rt)
	}
	slices.SortFunc(out, func(a, b *Route) int { return strings.Compare(a.Pattern, b.Pattern) })
	return out
}

// Validate checks r's path, query and header parameters and, unless
// skipBody, its body against route's operation. A path parameter's value
// is r.PathValue(name): what the mux bound, which is what the handler
// gets. A body is read whole and r.Body replaced by an in-memory copy for
// the handler, so the caller caps it first (http.MaxBytesReader); a cap hit
// surfaces as the *http.MaxBytesError in the returned error. Nil means the
// request is one the spec admits.
func (v *RequestValidator) Validate(r *http.Request, route *Route, skipBody bool) error {
	var pathParams map[string]string
	if len(route.Params) > 0 {
		pathParams = make(map[string]string, len(route.Params))
		for _, name := range route.Params {
			pathParams[name] = r.PathValue(name)
		}
	}
	in := &openapi3filter.RequestValidationInput{
		Request:    r,
		PathParams: pathParams,
		Route:      route.route,
		Options: &openapi3filter.Options{
			AuthenticationFunc:      authOK,
			ExcludeRequestBody:      skipBody,
			MultiError:              true,
			SkipSettingDefaults:     true,
			SchemaValidationOptions: v.opts,
		},
	}
	return openapi3filter.ValidateRequest(r.Context(), in)
}

// Message bounds: a clause per problem, a few problems, and never a whole
// body echoed back (a format error from the 2020-12 validator quotes the
// value, which may be megabytes of a journal entry).
const (
	describeMaxProblems = 4
	describeMaxClause   = 240
)

// DescribeRequestError renders a Validate error as the message of a 400
// bad_request: one clause per problem, each naming the parameter
// (`parameter "limit" in query: …`) or the body path (`request body at
// "/tiers": …`) and kin-openapi's reason.
func DescribeRequestError(err error) string {
	var parts []string
	for _, e := range flattenMulti(err) {
		if s := describeRequestError(e); s != "" && !slices.Contains(parts, s) {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return "request does not match the API specification"
	}
	if n := len(parts) - describeMaxProblems; n > 0 {
		parts = append(parts[:describeMaxProblems], fmt.Sprintf("and %d more", n))
	}
	return strings.Join(parts, "; ")
}

func flattenMulti(err error) []error {
	if me, ok := err.(openapi3.MultiError); ok {
		var out []error
		for _, e := range me {
			out = append(out, flattenMulti(e)...)
		}
		return out
	}
	if err == nil {
		return nil
	}
	return []error{err}
}

func describeRequestError(err error) string {
	var re *openapi3filter.RequestError
	if !errors.As(err, &re) {
		return clipClause(err.Error())
	}
	where := "request body"
	if re.Parameter != nil {
		where = fmt.Sprintf("parameter %q in %s", re.Parameter.Name, re.Parameter.In)
	}
	var reasons []string
	for _, e := range flattenMulti(re.Err) {
		reasons = append(reasons, describeReasons(e)...)
	}
	if len(reasons) == 0 {
		reasons = append(reasons, clipClause(re.Reason))
	}
	var sb strings.Builder
	for i, r := range reasons {
		if i > 0 {
			sb.WriteString("; ")
		}
		sb.WriteString(where)
		if strings.HasPrefix(r, "at ") {
			sb.WriteString(" ")
		} else {
			sb.WriteString(": ")
		}
		sb.WriteString(r)
	}
	return sb.String()
}

// describeReasons is one problem's clauses. A schema error gives one per
// failing leaf: a JSON pointer to the field when the error names one, then
// the reason. Anything else is its own text.
func describeReasons(err error) []string {
	var se *openapi3.SchemaError
	if errors.As(err, &se) {
		var out []string
		for _, leaf := range schemaLeaves(se) {
			if c := describeSchemaError(leaf); !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
		return out
	}
	var pe *openapi3filter.ParseError
	if errors.As(err, &pe) {
		var msg []string
		if p := pe.Path(); len(p) > 0 {
			var segs []string
			for _, s := range p {
				segs = append(segs, fmt.Sprint(s))
			}
			msg = append(msg, fmt.Sprintf("at %q", "/"+strings.Join(segs, "/")))
		}
		if pe.Reason != "" {
			msg = append(msg, pe.Reason)
		}
		if root := pe.RootCause(); root != nil {
			msg = append(msg, root.Error())
		}
		if len(msg) == 0 {
			msg = append(msg, "cannot be decoded")
		}
		return []string{clipClause(strings.Join(msg, ": "))}
	}
	return []string{clipClause(err.Error())}
}

// schemaLeaves walks a schema error down to the errors that have no
// schema errors under them: kin-openapi nests the causes of the JSON
// Schema 2020-12 validator (and the legacy validator's sub-schema errors)
// in Origin, as a MultiError, each cause a SchemaError that knows its path.
func schemaLeaves(se *openapi3.SchemaError) []*openapi3.SchemaError {
	var out []*openapi3.SchemaError
	for _, sub := range subErrors(se.Origin) {
		var sse *openapi3.SchemaError
		if errors.As(sub, &sse) {
			out = append(out, schemaLeaves(sse)...)
		}
	}
	if len(out) == 0 {
		return []*openapi3.SchemaError{se}
	}
	return out
}

// subErrors is the MultiError an origin wraps (kin-openapi's "validation
// failed due to: %w"), else the origin itself.
func subErrors(err error) []error {
	for e := err; e != nil; e = errors.Unwrap(e) {
		if me, ok := e.(openapi3.MultiError); ok {
			return me
		}
	}
	if err == nil {
		return nil
	}
	return []error{err}
}

// describeSchemaError is one leaf's clause. The legacy validator's Reason
// never includes the value (kin-openapi's contract); the 2020-12
// validator's error (reachable from the SchemaError) is rendered by kind,
// so neither does its message.
func describeSchemaError(se *openapi3.SchemaError) string {
	msg := se.Reason
	var ve *jsonschema.ValidationError
	if errors.As(se, &ve) {
		msg = kindMessage(ve.ErrorKind)
	} else if msg == "" {
		msg = fmt.Sprintf("does not match schema keyword %q", se.SchemaField)
	}
	if p := se.JSONPointer(); len(p) > 0 {
		return clipClause(fmt.Sprintf("at %q: %s", "/"+strings.Join(p, "/"), msg))
	}
	return clipClause(msg)
}

var kindPrinter = message.NewPrinter(language.English)

// kindMessage is a 2020-12 validation error's reason. The validator's own
// text for a pattern or format mismatch quotes the value, which may be a
// secret or megabytes long, so those two name only what was wanted.
func kindMessage(k jsonschema.ErrorKind) string {
	switch k := k.(type) {
	case *kind.Pattern:
		return fmt.Sprintf("does not match pattern %q", k.Want)
	case *kind.Format:
		return fmt.Sprintf("is not a valid %s", k.Want)
	}
	return k.LocalizedString(kindPrinter)
}

func clipClause(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > describeMaxClause {
		return s[:describeMaxClause] + "…"
	}
	return s
}
