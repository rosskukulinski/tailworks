package mgmt

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	v1 "github.com/rosskukulinski/tailworks/mgmt/api/v1"
)

// TestGatePathParamsDecodeOnce (#880): both gates read a path parameter as
// the mux binds it: the escaped path's segment, unescaped, so an encoded
// "/" is part of the value, not a separator. Before, roleGate split the
// decoded r.URL.Path: host h1 asking for /v1/hosts/h1%2Fx passed the
// own-record check (the gate saw "h1"; the handler was then given "h1/x"
// and answered 404), while tenantGate, reading EscapedPath(), refused the
// same shape in /v1/tenants/{id} with 403. Now both refuse it, 403, naming
// the whole segment.
func TestGatePathParamsDecodeOnce(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	srv := &Server{M: e.m, Self: SelfInfo{DNSName: "tw-mgmt.t.ts.net", Tailnet: "t.ts.net"}}
	a := &authzEnv{testEnv: e, t: t}
	whois := func(ctx context.Context, addr string) (WhoIsInfo, error) {
		switch addr {
		case nodeH1:
			return WhoIsInfo{NodeID: "nHOST1", Tags: []string{HostTag}, Login: "tagged-devices"}, nil
		case nodeH2:
			return WhoIsInfo{NodeID: "nHOST2", Tags: []string{HostTag}, Login: "tagged-devices"}, nil
		case nodeTeamA:
			return WhoIsInfo{NodeID: "nTA", Name: "pat.t.ts.net.", Login: "pat@example.com", Caps: []string{TenantAdminCap},
				CapValues: map[string][]json.RawMessage{TenantAdminCap: rawVals(fmt.Sprintf(`{"tenants": [%q], "actions": ["read"]}`, a.tn))}}, nil
		}
		return WhoIsInfo{}, fmt.Errorf("unknown")
	}
	val, err := v1.NewValidator()
	if err != nil {
		t.Fatal(err)
	}
	a.h = srv.TailnetHandler(whois, val.Middleware(specReporterAllow(t, e.specAllow))(srv.Handler()))
	a.tn = v1Tenant(t, e, "t.ts.net", nil)
	a.addHost("h1", nodeH1)
	a.addHost("h2", nodeH2)
	wantMsg := func(eb map[string]any, want string) {
		t.Helper()
		if msg, _ := eb["message"].(string); !strings.Contains(msg, want) {
			t.Errorf("message %q, want it to contain %q", msg, want)
		}
	}

	// The plain shape, pinned: a host reads its own record and no other's.
	if st, eb := a.call(nodeH1, "GET", "/v1/hosts/h1", nil, nil); st != 200 {
		t.Fatalf("own record: %d %v", st, eb)
	}
	wantMsg(a.fail(nodeH1, "GET", "/v1/hosts/h2", nil, 403, "forbidden"), "host h1 may not act as host h2")

	// From here the path parameter carries an encoded "/", which the spec's
	// patterns forbid; nothing enforces them at runtime (#970), which is
	// why the gates must read the segment the mux binds. The suite checks
	// every request against the spec, so tell it; responses are still
	// checked.
	e.expectSpecErr(func(err error) bool {
		return strings.Contains(err.Error(), "/v1/hosts/h1/") || strings.Contains(err.Error(), "/v1/tenants/"+a.tn+"/")
	})
	for _, path := range []string{
		"/v1/hosts/h1%2Fx",             // GET /v1/hosts/{id}: the mux binds id "h1/x"
		"/v1/hosts/h1%2Fx/assignments", // GET /v1/hosts/{id}/assignments
		"/v1/hosts/h1%2F..%2Fh2",       // id "h1/../h2": not cleaned, it is one segment
		"/v1/hosts/h1%2fx",             // lower-case escape
	} {
		eb := a.fail(nodeH1, "GET", path, nil, 403, "forbidden")
		id, _ := url.PathUnescape(strings.TrimPrefix(strings.TrimSuffix(path, "/assignments"), "/v1/hosts/"))
		wantMsg(eb, "host h1 may not act as host "+id)
	}

	// The tenant gate, same shape, same answer: the segment is the tenant.
	if st, eb := a.call(nodeTeamA, "GET", "/v1/tenants/"+a.tn, nil, nil); st != 200 {
		t.Fatalf("own tenant: %d %v", st, eb)
	}
	wantMsg(a.fail(nodeTeamA, "GET", "/v1/tenants/"+a.tn+"%2Fx", nil, 403, "tenant_forbidden"), "in tenant "+a.tn+"/x")
	wantMsg(a.fail(nodeTeamA, "GET", "/v1/tenants/"+a.tn+"%2Fx/usage", nil, 403, "tenant_forbidden"), "in tenant "+a.tn+"/x")
}

// TestPathParam: pathParam reads what the mux binds, for the shapes the
// gates see, checked against http.ServeMux itself.
func TestPathParam(t *testing.T) {
	t.Parallel()
	cases := []struct {
		pattern, path, name, want string
		ok                        bool
	}{
		{"GET /v1/hosts/{id}", "/v1/hosts/h1", "id", "h1", true},
		{"GET /v1/hosts/{id}", "/v1/hosts/h1%2Fx", "id", "h1/x", true},
		{"GET /v1/hosts/{id}/assignments", "/v1/hosts/h1%2Fx/assignments", "id", "h1/x", true},
		{"GET /v1/hosts/{id}", "/v1/hosts/h1%2fx", "id", "h1/x", true},
		{"GET /v1/hosts/{id}", "/v1/hosts/h1%2F..%2Fh2", "id", "h1/../h2", true},
		{"GET /v1/hosts/{id}", "/v1/hosts/a%20b", "id", "a b", true},
		{"GET /v1/hosts/{id}", "/v1/hosts/a+b", "id", "a+b", true},
		{"GET /v1/tenants/{id}/workloads/{workload}", "/v1/tenants/t1/workloads/w%2Fx", "workload", "w/x", true},
		{"GET /v1/tenants/{id}/workloads/{workload}", "/v1/tenants/t1/workloads/w%2Fx", "id", "t1", true},
		{"/v1/tenants/{id}", "/v1/tenants/t1", "id", "t1", true},  // no method
		{"GET /v1/hosts/{id}", "/v1/hosts/h1", "name", "", false}, // no such wildcard
		{"GET /v1/hosts/{id}", "/v1/hosts", "id", "", false},      // no segment there
	}
	for _, tc := range cases {
		r := httptest.NewRequest("GET", tc.path, nil)
		got, ok := pathParam(r, tc.pattern, tc.name)
		if got != tc.want || ok != tc.ok {
			t.Errorf("pathParam(%s, %s, %s) = %q, %v; want %q, %v", tc.pattern, tc.path, tc.name, got, ok, tc.want, tc.ok)
		}
		if !tc.ok || !strings.HasPrefix(tc.pattern, "GET ") {
			continue
		}
		mux := http.NewServeMux()
		bound := "(not served)"
		mux.HandleFunc(tc.pattern, func(w http.ResponseWriter, r *http.Request) { bound = r.PathValue(tc.name) })
		mux.ServeHTTP(httptest.NewRecorder(), r)
		if bound != got {
			t.Errorf("%s %s: the mux binds {%s} to %q, pathParam reads %q", tc.pattern, tc.path, tc.name, bound, got)
		}
	}
}
