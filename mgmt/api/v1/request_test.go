package v1

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
)

// TestRequestValidatorRoutes: one route per operation of the served spec
// (every /v1 operation and /mcp, not the OCI registry), keyed by the mux
// pattern, with the path parameters in path order.
func TestRequestValidatorRoutes(t *testing.T) {
	v, err := SharedRequestValidator()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := ServedSpec()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			n++
			rt := v.Route(method + " " + path)
			switch {
			case rt == nil:
				t.Errorf("%s %s: no route", method, path)
			case rt.OperationID != op.OperationID:
				t.Errorf("%s %s: route %s, want %s", method, path, rt.OperationID, op.OperationID)
			case rt.HasBody != (op.RequestBody != nil):
				t.Errorf("%s %s: HasBody %v, requestBody %v", method, path, rt.HasBody, op.RequestBody != nil)
			}
		}
	}
	routes := v.Routes()
	if len(routes) != n || n < 100 {
		t.Errorf("%d routes for %d served operations", len(routes), n)
	}
	for i := 1; i < len(routes); i++ {
		if routes[i-1].Pattern >= routes[i].Pattern {
			t.Errorf("routes not sorted: %q before %q", routes[i-1].Pattern, routes[i].Pattern)
		}
	}
	for _, rt := range routes {
		if _, path, _ := strings.Cut(rt.Pattern, " "); strings.HasPrefix(path, "/v2") {
			t.Errorf("%s: the registry is not served by mgmt", rt.Pattern)
		}
	}
	for pattern, op := range map[string]string{"POST /mcp": "MCPRequest", "GET /mcp": "MCPStream", "GET /v1/tenants": "ListTenants"} {
		if rt := v.Route(pattern); rt == nil || rt.OperationID != op {
			t.Errorf("%s: %+v, want %s", pattern, rt, op)
		}
	}
	rt := v.Route("POST /v1/tenants/{id}/workloads/{workload}/stores/{kind}/{name}/journal")
	if rt == nil || strings.Join(rt.Params, ",") != "id,workload,kind,name" || !rt.HasBody {
		t.Errorf("journal append route: %+v", rt)
	}
	if v.Route("GET /v1/nope") != nil {
		t.Error("a pattern outside the spec has a route")
	}
	// One validator per process.
	if v2, _ := SharedRequestValidator(); v2 != v {
		t.Error("SharedRequestValidator built a second validator")
	}
}

func validateReq(t *testing.T, v *RequestValidator, pattern, target, ct, body string, params map[string]string, skipBody bool) error {
	t.Helper()
	method, _, _ := strings.Cut(pattern, " ")
	var rd *bytes.Reader
	if body != "" || ct != "" {
		rd = bytes.NewReader([]byte(body))
	}
	var r *http.Request
	if rd != nil {
		r = httptest.NewRequest(method, "http://tw-mgmt"+target, rd)
	} else {
		r = httptest.NewRequest(method, "http://tw-mgmt"+target, nil)
	}
	if ct != "" {
		r.Header.Set("Content-Type", ct)
	}
	for k, val := range params {
		r.SetPathValue(k, val)
	}
	route := v.Route(pattern)
	if route == nil {
		t.Fatalf("no route %s", pattern)
	}
	return v.Validate(r, route, skipBody)
}

// TestRequestValidatorValidate: admitted requests pass; each kind of
// violation (#970) fails with an error DescribeRequestError renders as a
// clause naming the parameter or the body path, without the value.
func TestRequestValidatorValidate(t *testing.T) {
	v, err := SharedRequestValidator()
	if err != nil {
		t.Fatal(err)
	}
	host := map[string]string{"id": "h1"}
	secret := strings.Repeat("S3cr3t-", 800)
	const jsonCT = "application/json"
	for _, tc := range []struct {
		name, pattern, target, ct, body string
		params                          map[string]string
		skipBody                        bool
		want                            []string // all in the message; none: the request is admitted
		not                             []string
	}{
		{"list", "GET /v1/tenants", "/v1/tenants?limit=5", "", "", nil, false, nil, nil},
		{"unknown query parameter", "GET /v1/tenants", "/v1/tenants?bogus=1", "", "", nil, false, nil, nil},
		{"limit minimum", "GET /v1/tenants", "/v1/tenants?limit=0", "", "", nil, false, []string{`parameter "limit" in query`}, nil},
		{"limit maximum", "GET /v1/tenants", "/v1/tenants?limit=100000", "", "", nil, false, []string{`parameter "limit" in query`}, nil},
		{"enum", "GET /v1/audit", "/v1/audit?order=sideways", "", "", nil, false, []string{`parameter "order" in query`}, nil},
		{"path pattern", "GET /v1/hosts/{id}", "/v1/hosts/H!", "", "", map[string]string{"id": "H!"}, false, []string{`parameter "id" in path`}, nil},
		{"register", "PUT /v1/hosts/{id}", "/v1/hosts/h1", jsonCT, `{"capacityNodes":1,"tiers":["process"]}`, host, false, nil, nil},
		{"required field", "PUT /v1/hosts/{id}", "/v1/hosts/h1", jsonCT, `{"capacityNodes":1}`, host, false, []string{"request body", `"tiers"`}, nil},
		{"empty array", "PUT /v1/hosts/{id}", "/v1/hosts/h1", jsonCT, `{"capacityNodes":1,"tiers":[]}`, host, false, []string{`request body at "/tiers"`}, nil},
		{"unknown property", "PUT /v1/hosts/{id}", "/v1/hosts/h1", jsonCT, `{"capacityNodes":1,"tiers":["process"],"bogus":1}`, host, false, []string{"request body", `"bogus"`}, nil},
		{"letter case", "PUT /v1/hosts/{id}", "/v1/hosts/h1", jsonCT, `{"CapacityNodes":1,"tiers":["process"]}`, host, false, []string{"request body", `"CapacityNodes"`}, nil},
		{"body enum", "PUT /v1/hosts/{id}", "/v1/hosts/h1", jsonCT, `{"capacityNodes":1,"tiers":["process"],"os":"plan9"}`, host, false, []string{`request body at "/os"`}, nil},
		{"body minimum", "PUT /v1/hosts/{id}/status", "/v1/hosts/h1/status", jsonCT, `{"liveNodes":-1,"leases":[]}`, host, false, []string{`request body at "/liveNodes"`}, nil},
		{"wrong type", "PUT /v1/hosts/{id}/status", "/v1/hosts/h1/status", jsonCT, `[]`, host, false, []string{"request body"}, nil},
		{"not json", "PUT /v1/hosts/{id}/status", "/v1/hosts/h1/status", jsonCT, `{`, host, false, []string{"request body"}, nil},
		{"no body", "PUT /v1/hosts/{id}/status", "/v1/hosts/h1/status", "", "", host, false, []string{"request body"}, nil},
		{"no content type", "PUT /v1/hosts/{id}/status", "/v1/hosts/h1/status", "", `{"liveNodes":0,"leases":[]}`, host, false, []string{"request body", "Content-Type"}, nil},
		{"body skipped", "PUT /v1/hosts/{id}/status", "/v1/hosts/h1/status", jsonCT, `[]`, host, true, nil, nil},
		{"parameters still checked with the body skipped", "PUT /v1/hosts/{id}/status", "/v1/hosts/H!/status", jsonCT, `[]`, map[string]string{"id": "H!"}, true, []string{`parameter "id" in path`}, nil},
		{"merge patch", "PATCH /v1/tenants/{id}", "/v1/tenants/tn_1", "application/merge-patch+json", `{"maxObjects":5}`, map[string]string{"id": "tn_1"}, false, nil, nil},
		{"secret over maxLength", "PUT /v1/tenants/{id}/workloads/{workload}/secrets/{name}", "/v1/tenants/tn_1/workloads/support/secrets/API_KEY", jsonCT, `{"value":"` + secret + `"}`,
			map[string]string{"id": "tn_1", "workload": "support", "name": "API_KEY"}, false, []string{`request body at "/value"`}, []string{"S3cr3t-S3cr3t"}},
		{"mcp object", "POST /mcp", "/mcp", jsonCT, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil, false, nil, nil},
		{"mcp array", "POST /mcp", "/mcp", jsonCT, `[]`, nil, false, []string{"request body"}, nil},
	} {
		err := validateReq(t, v, tc.pattern, tc.target, tc.ct, tc.body, tc.params, tc.skipBody)
		if len(tc.want) == 0 {
			if err != nil {
				t.Errorf("%s: refused: %v", tc.name, DescribeRequestError(err))
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: admitted", tc.name)
			continue
		}
		msg := DescribeRequestError(err)
		for _, w := range tc.want {
			if !strings.Contains(msg, w) {
				t.Errorf("%s: %q lacks %q", tc.name, msg, w)
			}
		}
		for _, n := range tc.not {
			if strings.Contains(msg, n) {
				t.Errorf("%s: echoes the value: %q", tc.name, msg[:min(len(msg), 300)])
			}
		}
		if len(msg) > 1200 {
			t.Errorf("%s: %d-byte message", tc.name, len(msg))
		}
		t.Logf("%s: %s", tc.name, msg)
	}
}

// TestRequestValidatorBodyForHandler: a validated body is still there for
// the handler, byte for byte, defaults not written in.
func TestRequestValidatorBodyForHandler(t *testing.T) {
	v, err := SharedRequestValidator()
	if err != nil {
		t.Fatal(err)
	}
	const body = `{"capacityNodes":1,"tiers":["process"]}` // no os, no arch: the spec's defaults stay out
	r := httptest.NewRequest("PUT", "http://tw-mgmt/v1/hosts/h1", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.SetPathValue("id", "h1")
	if err := v.Validate(r, v.Route("PUT /v1/hosts/{id}"), false); err != nil {
		t.Fatal(DescribeRequestError(err))
	}
	got, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != body {
		t.Errorf("body after validation: %s", got)
	}
}

// TestRequestValidatorBigValueNotEchoed: a 1 MiB value that fails its
// format gives a clause, not the value.
func TestRequestValidatorBigValueNotEchoed(t *testing.T) {
	v, err := SharedRequestValidator()
	if err != nil {
		t.Fatal(err)
	}
	body := `{"after":0,"entries":[{"ckey":"k","data":"` + strings.Repeat("!", 1<<20) + `"}]}`
	err = validateReq(t, v, "POST /v1/tenants/{id}/workloads/{workload}/stores/{kind}/{name}/journal", "/v1/tenants/tn_1/workloads/support/stores/kv/sessions/journal?epoch=1", "application/json", body,
		map[string]string{"id": "tn_1", "workload": "support", "kind": "kv", "name": "sessions"}, false)
	if err == nil {
		t.Fatal("a 1 MiB non-base64 data was admitted")
	}
	msg := DescribeRequestError(err)
	if len(msg) > 1200 || strings.Contains(msg, strings.Repeat("!", 64)) {
		t.Errorf("message echoes the value (%d bytes): %.300s", len(msg), msg)
	}
	if !strings.Contains(msg, `request body at "/entries/0/data"`) {
		t.Errorf("message does not name the field: %q", msg)
	}
}

// TestDescribeRequestError pins the message's shape on synthetic errors:
// the fallback, flattening, dedup, the cap on problems and the clip.
func TestDescribeRequestError(t *testing.T) {
	if got := DescribeRequestError(nil); got != "request does not match the API specification" {
		t.Errorf("nil: %q", got)
	}
	if got := DescribeRequestError(errors.New("boom")); got != "boom" {
		t.Errorf("plain error: %q", got)
	}
	param := func(name, reason string) error {
		return &openapi3filter.RequestError{Parameter: &openapi3.Parameter{Name: name, In: "query"}, Reason: reason}
	}
	if got := DescribeRequestError(openapi3.MultiError{param("limit", "x"), openapi3.MultiError{param("limit", "x"), param("order", "y")}}); got != `parameter "limit" in query: x; parameter "order" in query: y` {
		t.Errorf("flatten and dedup: %q", got)
	}
	var many openapi3.MultiError
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		many = append(many, param(n, "bad"))
	}
	if got := DescribeRequestError(many); !strings.HasSuffix(got, `parameter "d" in query: bad; and 2 more`) || strings.Contains(got, `"e"`) {
		t.Errorf("cap: %q", got)
	}
	long := DescribeRequestError(&openapi3filter.RequestError{Reason: strings.Repeat("word ", 200)})
	if len(long) > len("request body: ")+describeMaxClause+len("…") || !strings.HasSuffix(long, "…") {
		t.Errorf("clip: %d bytes: %.80s", len(long), long)
	}
	// A schema error names its field by JSON pointer.
	se := &openapi3.SchemaError{Reason: "minimum", Value: 0}
	se.SchemaField = "minimum"
	if got := DescribeRequestError(&openapi3filter.RequestError{Err: se}); got != "request body: minimum" {
		t.Errorf("schema error without a pointer: %q", got)
	}
}
