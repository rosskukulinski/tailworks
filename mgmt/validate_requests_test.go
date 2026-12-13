package mgmt

// Tests for the request validator in the serving path (validate_requests.go;
// issues #970 and #1045): every served operation is behind it, it runs
// after the gates, and its 400 names what was wrong without echoing the
// request.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	v1 "github.com/rosskukulinski/tailworks/mgmt/api/v1"
)

// specProbe is a tailnet-fronted Server (TailnetHandler over Handler) with
// the principals the gates distinguish, so the order of the answers (401,
// 403, then the validator's 400) is testable.
type specProbe struct {
	t testing.TB
	e *testEnv
	h http.Handler
}

const (
	probeLocal  = "100.64.0.1:1" // mgmt's own node: the operator console
	probeAdmin  = "100.64.0.2:1" // a user holding AdminCap
	probeHost   = "100.64.0.3:1" // a tag:tw-host node, registered as h1 by probeFixtures
	probeUser   = "100.64.0.4:1" // a plain tailnet user
	probeNobody = "100.64.0.9:1" // WhoIs fails
)

func newSpecProbe(t testing.TB) *specProbe {
	e := newTestEnv(t)
	srv := &Server{M: e.m, Self: SelfInfo{DNSName: "tw-mgmt.t.ts.net", Tailnet: "t.ts.net", NodeID: "nMGMT"}}
	return &specProbe{t: t, e: e, h: srv.TailnetHandler(probeWhoIs, srv.Handler())}
}

func probeWhoIs(_ context.Context, addr string) (WhoIsInfo, error) {
	switch addr {
	case probeLocal:
		return WhoIsInfo{NodeID: "nMGMT", Tags: []string{MgmtTag}, Login: "tagged-devices", Name: "tw-mgmt.t.ts.net"}, nil
	case probeAdmin:
		return WhoIsInfo{NodeID: "nADM", Login: "alice@example.com", Caps: []string{AdminCap}}, nil
	case probeHost:
		return WhoIsInfo{NodeID: "nHOST1", Tags: []string{HostTag}, Login: "tagged-devices", Name: "tw-host-h1.t.ts.net"}, nil
	case probeUser:
		return WhoIsInfo{NodeID: "nEVE", Login: "eve@example.com"}, nil
	}
	return WhoIsInfo{}, errors.New("no such peer")
}

// send serves one raw request and returns the status, the typed error (nil
// on a 2xx) and the body.
func (p *specProbe) send(from, method, target, ct string, body []byte) (int, *Error, []byte) {
	r := httptest.NewRequest(method, "http://tw-mgmt.t.ts.net"+target, bytes.NewReader(body))
	if ct != "" {
		r.Header.Set("Content-Type", ct)
	}
	r.RemoteAddr = from
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, r)
	var e *Error
	if w.Code/100 != 2 {
		e = &Error{Status: w.Code}
		json.Unmarshal(w.Body.Bytes(), e)
	}
	return w.Code, e, w.Body.Bytes()
}

// json is send with a JSON body (merge-patch for PATCH).
func (p *specProbe) json(from, method, target string, body any) (int, *Error, []byte) {
	var b []byte
	ct := ""
	if body != nil {
		b, _ = json.Marshal(body)
		ct = "application/json"
		if method == http.MethodPatch {
			ct = "application/merge-patch+json"
		}
	}
	return p.send(from, method, target, ct, b)
}

// fixtures creates tenant tn-spec and registers host h1, bound to probeHost's
// node (the flow of TestTailnetAuth), and returns the tenant.
func (p *specProbe) fixtures() string {
	p.t.Helper()
	const tn = "tn-spec"
	if st, e, _ := p.json(probeAdmin, "POST", "/v1/tenants", map[string]any{"tenantID": tn, "tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": p.e.keyFile}); st != 201 {
		p.t.Fatalf("create tenant: %d %v", st, e)
	}
	var hj struct {
		RegistrationSecret string `json:"registrationSecret"`
	}
	st, e, b := p.json(probeAdmin, "POST", "/v1/hosts", map[string]any{"hostID": "h1", "tenantID": tn})
	if st != 201 {
		p.t.Fatalf("create host: %d %v", st, e)
	}
	json.Unmarshal(b, &hj)
	if st, e, _ := p.json(probeHost, "PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 10, "tiers": []string{"process"}, "registrationSecret": hj.RegistrationSecret}); st/100 != 2 {
		p.t.Fatalf("register host: %d %v", st, e)
	}
	return tn
}

// specViolation is one request the spec refuses, aimed at one parameter or
// the body of an operation, and the start of the message the validator must
// answer with (DescribeRequestError's shape), which neither the generated
// parameter binder ("Invalid format for parameter …") nor a handler
// produces.
type specViolation struct {
	op, kind, method, target, ct string
	body                         []byte
	want                         string
}

// TestSpecValidatorCoversEveryOperation is the drift test of #970: every
// operation of api/openapi.yaml that mgmt serves is behind the validator.
// Structurally, the validator's route table is exactly the spec's served
// operations and includes every pattern the generated server registers
// (which is how a handler is reached), plus /mcp. Behaviourally, for every
// constraint the spec puts on an operation's path parameters, query
// parameters and body, one request breaking it is answered 400 bad_request
// by the validator, as the operator admitted everywhere (local), so the
// refusal can only come from the validator.
func TestSpecValidatorCoversEveryOperation(t *testing.T) {
	val, err := v1.SharedRequestValidator()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := v1.ServedSpec()
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]*v1.Route{}
	for _, rt := range val.Routes() {
		routes[rt.Pattern] = rt
	}

	// 1. The route table is the served spec.
	served := 0
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			served++
			rt := routes[method+" "+path]
			if rt == nil {
				t.Errorf("%s %s (%s): served by the spec, unknown to the validator", method, path, op.OperationID)
			} else if rt.OperationID != op.OperationID {
				t.Errorf("%s %s: validator route is %s, want %s", method, path, rt.OperationID, op.OperationID)
			}
		}
	}
	if served != len(routes) || served < 100 {
		t.Errorf("validator has %d routes, the served spec %d operations", len(routes), served)
	}
	// Every pattern the generated server registers resolves, on the real
	// mux, to itself, and has a validator route: no generated handler is
	// reachable except through a pattern the validator knows.
	roles, err := v1.OperationRoles()
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	v1.HandlerWithOptions(&v1api{s: &Server{}}, v1.StdHTTPServerOptions{BaseRouter: mux})
	for pattern := range roles {
		if routes[pattern] == nil {
			t.Errorf("%s: generated route without a validator route", pattern)
		}
		method, path, _ := strings.Cut(pattern, " ")
		concrete := regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(path, "x1")
		if _, got := mux.Handler(httptest.NewRequest(method, "http://mgmt"+concrete, nil)); got != pattern {
			t.Errorf("%s: the mux resolves %s %s to %q", pattern, method, concrete, got)
		}
	}
	for pattern := range routes {
		if _, ok := roles[pattern]; !ok && !strings.HasSuffix(pattern, " "+MCPPath) {
			t.Errorf("%s: validator route that is neither a generated route nor /mcp", pattern)
		}
	}

	// 2. One refused request per constraint, through the real stack.
	p := newSpecProbe(t)
	p.e.expectSpecErr(func(error) bool { return true }) // the suite's reporter: these violations are the point
	var violations []specViolation
	unconstrained := []string{}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			vs := specViolationsOf(t, method, path, item, op)
			if len(vs) == 0 {
				unconstrained = append(unconstrained, op.OperationID)
			}
			violations = append(violations, vs...)
		}
	}
	slices.SortFunc(violations, func(a, b specViolation) int {
		return strings.Compare(a.op+" "+a.kind+" "+a.target, b.op+" "+b.kind+" "+b.target)
	})
	if len(violations) < 150 {
		t.Fatalf("only %d violations derived from the spec; the generator is broken", len(violations))
	}
	for _, v := range violations {
		st, e, body := p.send(probeLocal, v.method, v.target, v.ct, v.body)
		switch {
		case st != 400 || e == nil || e.Code != "bad_request":
			t.Errorf("%s %s (%s %s): %d %s, want 400 bad_request from the validator", v.op, v.kind, v.method, v.target, st, clipBytes(body))
		case !strings.HasPrefix(e.Message, v.want):
			t.Errorf("%s %s (%s %s): 400 %q, want the validator's message (%q…)", v.op, v.kind, v.method, v.target, e.Message, v.want)
		}
	}
	slices.Sort(unconstrained)
	t.Logf("%d violations over %d operations; operations the spec constrains nowhere (nothing to enforce): %v", len(violations), served-len(unconstrained), unconstrained)
}

// specViolationsOf derives, from the spec alone, the requests
// TestSpecValidatorCoversEveryOperation sends for one operation: the other
// parameters take values the spec admits (specFixtures), so the aimed-at
// constraint is the only problem.
func specViolationsOf(t *testing.T, method, path string, item *openapi3.PathItem, op *openapi3.Operation) []specViolation {
	t.Helper()
	var params []*openapi3.Parameter
	for _, p := range item.Parameters {
		params = append(params, p.Value)
	}
	for _, p := range op.Parameters {
		params = append(params, p.Value)
	}
	// The valid request: path and required query parameters.
	pathValues := map[string]string{}
	query := url.Values{}
	for _, p := range params {
		switch p.In {
		case openapi3.ParameterInPath:
			pathValues[p.Name] = specFixtures.paramDefault(path, p.Name)
			if s := p.Schema.Value; s.Pattern != "" && !regexp.MustCompile(s.Pattern).MatchString(pathValues[p.Name]) {
				t.Fatalf("%s %s: fixture %q for {%s} fails the spec's pattern %s; fix fuzzFixtures.paramDefault", method, path, pathValues[p.Name], p.Name, s.Pattern)
			}
		case openapi3.ParameterInQuery:
			if p.Required {
				query.Set(p.Name, specValidValue(p.Name, p.Schema.Value))
			}
		}
	}
	target := func(pathValues map[string]string, query url.Values) string {
		u := path
		for name, v := range pathValues {
			u = strings.Replace(u, "{"+name+"}", url.PathEscape(v), 1)
		}
		if len(query) > 0 {
			u += "?" + query.Encode()
		}
		return u
	}
	var out []specViolation
	for _, p := range params {
		bad, ok := specBadValue(p.Schema.Value)
		if !ok {
			continue
		}
		v := specViolation{op: op.OperationID, method: method, want: fmt.Sprintf("parameter %q in %s", p.Name, p.In)}
		switch p.In {
		case openapi3.ParameterInPath:
			pv := map[string]string{}
			for k, s := range pathValues {
				pv[k] = s
			}
			pv[p.Name] = bad
			v.kind, v.target = "path:"+p.Name, target(pv, query)
		case openapi3.ParameterInQuery:
			q := url.Values{}
			for k, s := range query {
				q[k] = s
			}
			q.Set(p.Name, bad)
			v.kind, v.target = "query:"+p.Name, target(pathValues, q)
		default:
			continue
		}
		if rb := op.RequestBody; rb != nil && rb.Value.Required {
			// A required body the spec admits, so the aimed-at parameter
			// is the only problem; for a schema with required fields the
			// body would need them, so these operations send none and
			// accept the body clause after the parameter's.
			v.ct, v.body = specBodyMediaType(method, rb.Value), []byte("{}")
		}
		out = append(out, v)
	}
	rb := op.RequestBody
	if _, exempt := specBodyExempt[op.OperationID]; rb == nil || exempt {
		return out
	}
	ct := specBodyMediaType(method, rb.Value)
	if ct == "" {
		return out
	}
	schema := rb.Value.Content[ct].Schema.Value
	body := func(kind string, b []byte, hasCT bool) specViolation {
		v := specViolation{op: op.OperationID, kind: "body:" + kind, method: method, target: target(pathValues, query), body: b, want: "request body"}
		if hasCT {
			v.ct = ct
		}
		return v
	}
	if rb.Value.Required {
		out = append(out, body("required", nil, true))
	}
	if schema.Type.Is("object") {
		out = append(out, body("type", []byte(`[]`), true))
		out = append(out, body("content-type", []byte(`{}`), false))
	}
	if ap := schema.AdditionalProperties.Has; ap != nil && !*ap {
		out = append(out, body("additionalProperties", []byte(`{"twBogusProperty":1}`), true))
	}
	return out
}

// specFixtures are the path parameter values the drift test uses; they
// satisfy every pattern in the spec (checked), and the resources need not
// exist: the validator answers before any lookup.
var specFixtures = fuzzFixtures{tenant: "tn-spec", deployment: "dp-spec", object: "obj-spec", epoch: 1}

// specBadValue is a value outside a parameter's schema that the generated
// binder still binds (a number for an integer, any string for a string), so
// the refusal must be the validator's. No value for a schema with only a
// type, a format or a boolean: those the binder refuses first.
func specBadValue(s *openapi3.Schema) (string, bool) {
	switch {
	case len(s.Enum) > 0:
		return "tw-bogus", true
	case s.Type.Is("array") && s.Items != nil:
		return specBadValue(s.Items.Value)
	case s.Min != nil:
		return strconv.FormatFloat(*s.Min-1, 'f', -1, 64), true
	case s.Max != nil:
		return strconv.FormatFloat(*s.Max+1, 'f', -1, 64), true
	case s.MaxLength != nil:
		return strings.Repeat("a", int(*s.MaxLength)+1), true
	case s.Pattern != "" && !regexp.MustCompile(s.Pattern).MatchString("!"):
		return "!", true
	}
	return "", false
}

// specValidValue is a value a required query parameter's schema admits.
func specValidValue(name string, s *openapi3.Schema) string {
	switch {
	case len(s.Enum) > 0:
		return fmt.Sprint(s.Enum[0])
	case s.Type.Is("integer"), s.Type.Is("number"):
		v := 1.0
		if s.Min != nil && *s.Min > v {
			v = *s.Min
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	case s.Type.Is("boolean"):
		return "true"
	case s.Type.Is("array") && s.Items != nil:
		return specValidValue(name, s.Items.Value)
	case s.Format == "date-time":
		return "2026-01-01T00:00:00Z"
	}
	for _, c := range []string{specFixtures.paramDefault("/v1/tenants/"+name, name), "support", "a"} {
		if s.Pattern == "" || regexp.MustCompile(s.Pattern).MatchString(c) {
			return c
		}
	}
	return "a"
}

// specBodyMediaType is the JSON media type an operation's body is sent as:
// merge-patch for PATCH, else application/json ("" for a body that is
// neither, like the release artifact's octet-stream).
func specBodyMediaType(method string, rb *openapi3.RequestBody) string {
	if method == http.MethodPatch && rb.Content.Get("application/merge-patch+json") != nil {
		return "application/merge-patch+json"
	}
	if rb.Content.Get("application/json") != nil {
		return "application/json"
	}
	return ""
}

// TestSpecValidatorAfterTheGates: a spec-invalid request from a caller the
// gates refuse is answered by the gates (401, 403), so validation errors
// leak nothing to unauthenticated or unauthorized callers; the same request
// from an admitted caller is the validator's 400.
func TestSpecValidatorAfterTheGates(t *testing.T) {
	p := newSpecProbe(t)
	p.e.expectSpecErr(func(error) bool { return true })
	const target = "/v1/tenants?limit=0"
	for _, tc := range []struct {
		from string
		st   int
		code string
	}{
		{probeNobody, 401, "no_identity"},
		{probeUser, 403, "not_admin"},
		{probeHost, 403, "host_not_registered"}, // not registered yet
		{probeAdmin, 400, "bad_request"},
		{probeLocal, 400, "bad_request"},
	} {
		if st, e, body := p.send(tc.from, "GET", target, "", nil); st != tc.st || e == nil || e.Code != tc.code {
			t.Errorf("%s as %s: %d %s, want %d %s", target, tc.from, st, clipBytes(body), tc.st, tc.code)
		}
	}
	// A registered host acting as another host: the identity gate (403),
	// not the validator, although h1%2Fx fails the hostID pattern.
	p.fixtures()
	if st, e, body := p.send(probeHost, "GET", "/v1/hosts/h1%2Fx", "", nil); st != 403 || e == nil || e.Code != "forbidden" {
		t.Errorf("GET /v1/hosts/h1%%2Fx as h1: %d %s, want 403 forbidden from the identity gate", st, clipBytes(body))
	}
	if st, e, body := p.send(probeHost, "GET", "/v1/hosts/h1?bogus=1", "", nil); st != 200 {
		t.Errorf("GET /v1/hosts/h1 as h1: %d %v %s, want 200 (an unknown query parameter is not a violation)", st, e, clipBytes(body))
	}
}

// TestSpecValidatorMessages pins the 400s of #1045's classes: the message
// names the parameter or the body path, a secret in a refused body is not
// echoed, the host body cap keeps readJSON's message, /mcp refuses a body
// that is not an object, and admitted requests still get through.
func TestSpecValidatorMessages(t *testing.T) {
	p := newSpecProbe(t)
	p.e.expectSpecErr(func(error) bool { return true })
	tn := p.fixtures()
	base := "/v1/tenants/" + tn + "/workloads/support"
	secret := strings.Repeat("S3cr3t-", 800) // 5600 > SecretPut.value's maxLength
	for _, tc := range []struct {
		name, from, method, target, ct string
		body                           string
		st                             int
		has                            []string // in the message
		not                            []string // never in the message
	}{
		{"query minimum", probeAdmin, "GET", "/v1/tenants?limit=0", "", "", 400, []string{`parameter "limit" in query`}, nil},
		{"query enum", probeAdmin, "GET", "/v1/audit?order=sideways", "", "", 400, []string{`parameter "order" in query`}, nil},
		{"path pattern (#1045 case 1)", probeAdmin, "GET", "/v1/tenants/" + tn + "/workloads/Support/public", "", "", 400, []string{`parameter "workload" in path`}, nil},
		{"required body field", probeHost, "PUT", "/v1/hosts/h1", "application/json", `{"capacityNodes":1}`, 400, []string{"request body", "tiers"}, nil},
		{"unknown body property", probeHost, "PUT", "/v1/hosts/h1", "application/json", `{"capacityNodes":1,"tiers":["process"],"bogus":1}`, 400, []string{"request body", "bogus"}, nil},
		{"letter case is not a match", probeAdmin, "POST", "/v1/hosts", "application/json", `{"hostID":"h-case","tenAntID":"` + tn + `"}`, 400, []string{"request body", "tenAntID"}, nil},
		{"body minimum", probeHost, "PUT", "/v1/hosts/h1/status", "application/json", `{"liveNodes":-1,"leases":[]}`, 400, []string{"request body", "liveNodes"}, nil},
		{"body enum", probeHost, "PUT", "/v1/hosts/h1", "application/json", `{"capacityNodes":1,"tiers":["process"],"os":"plan9"}`, 400, []string{"request body", "os"}, nil},
		{"empty required body", probeAdmin, "POST", base + "/policy", "application/json", ``, 400, []string{"request body", "required"}, nil},
		{"no Content-Type", probeAdmin, "POST", "/v1/hosts", "", `{"hostID":"h-ct","tenantID":"` + tn + `"}`, 400, []string{"request body", "Content-Type"}, nil},
		{"secret not echoed", probeAdmin, "PUT", base + "/secrets/API_KEY", "application/json", `{"value":"` + secret + `"}`, 400, []string{"request body", "value"}, []string{"S3cr3t-S3cr3t"}},
		{"mcp array", probeAdmin, "POST", MCPPath, "application/json", `[]`, 400, []string{"request body"}, nil},
		{"mcp string", probeAdmin, "POST", MCPPath, "application/json", `"x"`, 400, []string{"request body"}, nil},
		{"mcp truncated", probeAdmin, "POST", MCPPath, "application/json", `{`, 400, []string{"request body"}, nil},
		{"mcp empty", probeAdmin, "POST", MCPPath, "application/json", ``, 400, []string{"request body"}, nil},
		// Admitted requests reach their handlers.
		{"mcp ping", probeAdmin, "POST", MCPPath, "application/json", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, 200, nil, nil},
		{"heartbeat", probeHost, "PUT", "/v1/hosts/h1/status", "application/json", `{"liveNodes":0,"leases":[],"containers":[]}`, 200, nil, nil},
		{"list", probeAdmin, "GET", "/v1/tenants?limit=5", "", "", 200, nil, nil},
		{"secret put", probeAdmin, "PUT", base + "/secrets/API_KEY", "application/json", `{"value":"ok"}`, 201, nil, nil},
	} {
		st, e, body := p.send(tc.from, tc.method, tc.target, tc.ct, []byte(tc.body))
		if st != tc.st {
			t.Errorf("%s: %s %s: %d %s, want %d", tc.name, tc.method, tc.target, st, clipBytes(body), tc.st)
			continue
		}
		if tc.st != 400 {
			continue
		}
		if e.Code != "bad_request" {
			t.Errorf("%s: code %s, want bad_request", tc.name, e.Code)
		}
		for _, s := range tc.has {
			if !strings.Contains(e.Message, s) {
				t.Errorf("%s: message %q does not name %q", tc.name, e.Message, s)
			}
		}
		for _, s := range tc.not {
			if strings.Contains(e.Message, s) {
				t.Errorf("%s: message echoes the request: %q", tc.name, clipString(e.Message))
			}
		}
		if len(e.Message) > 1200 {
			t.Errorf("%s: message is %d bytes", tc.name, len(e.Message))
		}
		t.Logf("%s: 400 %s", tc.name, e.Message)
	}

	// The host role's body cap (roleGate, 1 MiB) is hit by the validator's
	// read, with readJSON's message.
	big := `{"liveNodes":0,"leases":[],"purgedTenants":["` + strings.Repeat("t", hostBodyLimit) + `"]}`
	if st, e, body := p.send(probeHost, "PUT", "/v1/hosts/h1/status", "application/json", []byte(big)); st != 400 || e == nil || e.Message != fmt.Sprintf("request body exceeds %d bytes", hostBodyLimit) {
		t.Errorf("1 MiB heartbeat: %d %s, want 400 \"request body exceeds %d bytes\"", st, clipBytes(body), hostBodyLimit)
	}
}

// TestHostTiersNeverNull (#1045 class 7): a registration without tiers is
// refused, and a host record that has none (older rows) is answered with an
// empty array, as the Host schema says.
func TestHostTiersNeverNull(t *testing.T) {
	p := newSpecProbe(t)
	p.e.expectSpecErr(func(error) bool { return true })
	p.fixtures()
	for _, body := range []string{`{"capacityNodes":1}`, `{"capacityNodes":1,"tiers":[]}`} {
		if st, e, b := p.send(probeHost, "PUT", "/v1/hosts/h1", "application/json", []byte(body)); st != 400 || e == nil || !strings.Contains(e.Message, "tiers") {
			t.Errorf("register with %s: %d %s, want 400 naming tiers", body, st, clipBytes(b))
		}
	}
	ctx := context.Background()
	h, err := p.e.m.store.GetHost(ctx, "h1")
	if err != nil {
		t.Fatal(err)
	}
	h.Tiers = nil
	if err := p.e.m.store.UpsertHost(ctx, h); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/v1/hosts/h1", "/v1/hosts"} {
		_, _, body := p.send(probeAdmin, "GET", target, "", nil)
		if !bytes.Contains(body, []byte(`"tiers":[]`)) || bytes.Contains(body, []byte(`"tiers":null`)) {
			t.Errorf("GET %s with no tiers stored: %s, want \"tiers\":[]", target, clipBytes(body))
		}
	}
}
