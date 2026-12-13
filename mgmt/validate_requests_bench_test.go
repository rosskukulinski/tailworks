package mgmt

// Benchmarks for the request validator in the serving path (#970): what
// validating a heartbeat and a 1 MiB journal append costs, against the
// same requests served without it (Server.specValidationOff), and the
// validator alone. Run with
//
//	go test -run '^$' -bench 'SpecValidation|RequestValidatorOnly' -benchmem ./mgmt/

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/kvwire"
	v1 "github.com/rosskukulinski/tailworks/mgmt/api/v1"
)

// benchEnv is a tenant with workload support deployed and host h1
// registered and holding its lease, behind a LocalHandler over srv, whose
// specValidationOff the benchmarks toggle. The journal append's head and
// incarnation carry over between iterations.
type benchEnv struct {
	e      *testEnv
	srv    *Server
	h      http.Handler
	tenant string
	epoch  int64

	after       int64
	incarnation string
}

func newBenchEnv(b *testing.B) *benchEnv {
	e := newTestEnv(b)
	c, h1 := e.c, e.asHost("h1")
	var tn struct{ TenantID string }
	c.ok("POST", "/v1/tenants", map[string]any{"tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": e.keyFile}, &tn)
	h1.ok("PUT", "/v1/hosts/h1", map[string]any{"capacityNodes": 100, "tiers": []string{"process"}}, nil)
	bundle := makeBundle(b, map[string]string{"tailworks.jsonc": testTwJSONC, "dist/index.js": "export default {}"})
	var dep DeployResponse
	c.ok("POST", "/v1/deployments", map[string]any{"tenantID": tn.TenantID, "workload": "support", "bundle": bundle}, &dep)
	keepLease(b, e.m, "h1", tn.TenantID, "support", dep.Epoch)
	srv := &Server{M: e.m}
	return &benchEnv{e: e, srv: srv, h: LocalHandler(srv.Handler(), e.token), tenant: tn.TenantID, epoch: dep.Epoch}
}

// asHost serves one JSON request as host h1.
func (be *benchEnv) asHost(method, target string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://tw-mgmt"+target, bytes.NewReader(body))
	r.Header.Set(HostTokenHeader, be.e.token)
	r.Header.Set("Tw-Host-ID", "h1")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	be.h.ServeHTTP(w, r)
	return w
}

// benchHeartbeat is a host's heartbeat body: the lease it holds, no
// containers.
func benchHeartbeat(tenant string, epoch int64) []byte {
	return fmt.Appendf(nil, `{"liveNodes":3,"workloads":1,"leases":[{"namespace":%q,"epoch":%d}],"containers":[]}`, LeaseName(tenant, "support"), epoch)
}

// benchJournalData is the data of a 1 MiB kv entry for key k, as the
// append body carries it (base64).
func benchJournalData() string {
	return base64.StdEncoding.EncodeToString(kvwire.Encode(kvwire.Header{Key: "k"}, bytes.Repeat([]byte{'x'}, 1<<20)))
}

func (be *benchEnv) journalPath() string {
	return "/v1/tenants/" + be.tenant + "/workloads/support/stores/kv/sessions/journal?epoch=" + strconv.FormatInt(be.epoch, 10)
}

// appendBody is the next append: one entry under ckey k, which supersedes
// the previous iteration's (so the store holds one entry), conditional on
// the head the previous append returned.
func (be *benchEnv) appendBody(data string) []byte {
	return fmt.Appendf(nil, `{"after":%d,"incarnation":%q,"entries":[{"ckey":"k","data":%q}]}`, be.after, be.incarnation, data)
}

func (be *benchEnv) appended(b *testing.B, w *httptest.ResponseRecorder) {
	if w.Code != 201 {
		b.Fatalf("append: %d %s", w.Code, w.Body)
	}
	var res struct {
		Incarnation string `json:"incarnation"`
		Head        int64  `json:"head"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		b.Fatal(err)
	}
	be.after, be.incarnation = res.Head, res.Incarnation
}

// BenchmarkSpecValidation serves a heartbeat and a 1 MiB journal append
// through the whole stack (LocalHandler, role gate, mux, validator,
// handler, store), with the validator and without.
func BenchmarkSpecValidation(b *testing.B) {
	be := newBenchEnv(b)
	heartbeat := benchHeartbeat(be.tenant, be.epoch)
	data := benchJournalData()
	for _, mode := range []struct {
		name string
		off  bool
	}{
		{"validated", false},
		{"unvalidated", true},
	} {
		be.srv.specValidationOff = mode.off
		b.Run("heartbeat/"+mode.name, func(b *testing.B) {
			for b.Loop() {
				if w := be.asHost("PUT", "/v1/hosts/h1/status", heartbeat); w.Code != 200 {
					b.Fatalf("heartbeat: %d %s", w.Code, w.Body)
				}
			}
		})
		b.Run("journal1MiB/"+mode.name, func(b *testing.B) {
			for b.Loop() {
				be.appended(b, be.asHost("POST", be.journalPath(), be.appendBody(data)))
			}
		})
	}
}

// BenchmarkRequestValidatorOnly is the validator by itself on the same two
// requests (the body is read and parsed, parameters checked).
func BenchmarkRequestValidatorOnly(b *testing.B) {
	val, err := v1.SharedRequestValidator()
	if err != nil {
		b.Fatal(err)
	}
	const tenant = "tn-bench"
	journal := "/v1/tenants/" + tenant + "/workloads/support/stores/kv/sessions/journal?epoch=1"
	append1MiB := fmt.Appendf(nil, `{"after":0,"incarnation":"","entries":[{"ckey":"k","data":%q}]}`, benchJournalData())
	for _, tc := range []struct {
		name, pattern, method, target string
		params                        map[string]string
		body                          []byte
		skipBody                      bool
	}{
		{"heartbeat", "PUT /v1/hosts/{id}/status", "PUT", "/v1/hosts/h1/status", map[string]string{"id": "h1"}, benchHeartbeat(tenant, 1), false},
		{"heartbeat-params-only", "PUT /v1/hosts/{id}/status", "PUT", "/v1/hosts/h1/status", map[string]string{"id": "h1"}, benchHeartbeat(tenant, 1), true},
		{"journal1MiB", "POST /v1/tenants/{id}/workloads/{workload}/stores/{kind}/{name}/journal", "POST", journal,
			map[string]string{"id": tenant, "workload": "support", "kind": "kv", "name": "sessions"}, append1MiB, false},
		{"journal1MiB-params-only", "POST /v1/tenants/{id}/workloads/{workload}/stores/{kind}/{name}/journal", "POST", journal,
			map[string]string{"id": tenant, "workload": "support", "kind": "kv", "name": "sessions"}, append1MiB, true},
	} {
		route := val.Route(tc.pattern)
		if route == nil {
			b.Fatalf("no route %s", tc.pattern)
		}
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				r := httptest.NewRequest(tc.method, "http://tw-mgmt"+tc.target, bytes.NewReader(tc.body))
				r.Header.Set("Content-Type", "application/json")
				for k, v := range tc.params {
					r.SetPathValue(k, v)
				}
				if err := val.Validate(r, route, tc.skipBody); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
