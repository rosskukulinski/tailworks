package mgmt

// FuzzV1Spec: differential fuzz of mgmt's /v1 and /mcp handlers against the
// OpenAPI document (issue #950; security/audit-2026-12/fuzzing.md §5,
// inventory rows 23 and 24). Input: tenants, admins, hosts and agents on the
// tailnet (THREAT-MODEL.md boundaries B4, B6, B7). Until #970 nothing in
// production checked a request against api/openapi.yaml: the generated
// server bound the parameters as strings, and each handler's typed decode
// and own checks were the whole validation. Since then the request validator
// of mgmt/validate_requests.go refuses every spec-invalid request before the
// handler, and this harness is its regression test: the spec is a free
// oracle, and the kin-openapi verdict on each request is compared with the
// server's.
//
// One input is (operation, principal, path parameters, query, body). The
// harness picks the operation from the embedded spec (an unknown name is
// hashed to one), builds the request as a tailnet caller of that kind
// (fuzzPrincipals) and serves it through Server.TailnetHandler on one mgmt: a
// testEnv built once per process, with fixtures the fuzzer may destroy and
// ensureFixtures recreates (a tenant, a registered host, a deployment, an
// object, a queue, a KV store, a secret). Path parameters are one per line, in
// path order; the ones the input leaves out take the fixture's value, so a
// mutation can aim at one parameter while the others stay valid. {tenant},
// {deployment}, {object}, {epoch}, {volume}, {bundle} and {keyfile} anywhere
// in the input are replaced by the fixtures' values.
//
// Oracle, per request:
//
//   - the handler never panics (the engine reports that itself);
//   - the response status is one the operation lists, or a generic one the
//     stack produces before any handler: 401 (WhoIs failed), 403 (the role
//     gate, the host identity gate, tenant scope), 400 (parameter binding,
//     body limits), 404 (no such route), 405, and 307 only when the request
//     path is not canonical (http.ServeMux redirects "//" and ".." segments
//     before routing);
//   - the response body validates against the schema the spec gives for that
//     status (the `default` response is the typed Error; the suite's specGaps
//     are known and only logged);
//   - a request the spec forbids (a path or query parameter outside its
//     pattern, enum or bounds; a body that fails the request schema) is
//     answered 4xx: never 2xx ("accepted") and never 5xx ("server-error").
//     The bodies validate_requests.go exempts (specBodyExempt: the release
//     artifact's raw bytes, the journal append's hot path) are the handler's
//     to check, so a body-only violation there is not a miss.
//
// A miss is recorded once per (operation, kind). By default it is logged and
// the seed run stays green; TW_FUZZ_STRICT=1 (make fuzz) makes it fatal.
// A miss whose fix has landed is fatal either way: every "accepted" miss
// (#970, #1045: the validator now refuses the request) and the ones in
// fuzzFixedMisses. TW_FUZZ_MISSES=<dir> writes each new (operation, kind)
// as a corpus file there: that is how the seeds under
// testdata/fuzz/FuzzV1Spec were collected; the "accepted" seeds are the
// validator's regression corpus, the kvwire 500's (#1046) its own.
//
// `go test -v -run '^FuzzV1Spec$' ./mgmt/` prints, at the end, the misses by
// kind and, for every spec-invalid request from a caller the operation
// admits, what answered it: "400 bad_request" means it was refused before
// the handler; anything else means the handler saw it.

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"

	"github.com/rosskukulinski/tailworks/api"
	"github.com/rosskukulinski/tailworks/internal/oci"
)

// fuzzPrincipals are the tailnet callers the harness can be: the input's
// principal is an index into this list, modulo its length. Each has its own
// RemoteAddr (fuzzAddr), which the env's WhoIs resolves.
var fuzzPrincipals = []string{
	"local",             // mgmt's own node: the operator console (Principal.Kind local)
	"admin",             // a user holding AdminCap
	"host",              // the registered host h1 (tag:tw-host, bound to its node)
	"tenant-admin",      // a user holding TenantAdminCap for the fixture tenant, every action
	"mcp",               // a user holding MCPCap only: /mcp and nothing else
	"user",              // a plain tailnet user: 403 not_admin
	"host-unregistered", // a tag:tw-host node that never registered: 403 host_not_registered
	"nobody",            // WhoIs fails: 401 no_identity
}

const (
	fpLocal = iota
	fpAdmin
	fpHost
	fpTenantAdmin
	fpMCP
	fpUser
	fpHostUnregistered
	fpNobody
)

func fuzzAddr(p int) string { return fmt.Sprintf("100.64.0.%d:1", p+1) }

// fuzzGenericStatus are the statuses the stack answers before any handler,
// accepted on an operation that lists neither them nor a default response.
var fuzzGenericStatus = map[int]bool{400: true, 401: true, 403: true, 404: true, 405: true}

func FuzzV1Spec(f *testing.F) {
	env := newFuzzSpecEnv(f)
	f.Cleanup(func() { env.summary(f) })
	seeded := map[string]bool{}
	for _, s := range slices.Concat(fuzzV1ValidSeeds, fuzzV1ShapeSeeds) {
		if _, ok := env.byID[s.op]; !ok {
			f.Fatalf("seed names no operation %q", s.op)
		}
		seeded[s.op] = true
		f.Add(s.op, s.p, s.params, s.query, []byte(s.body))
	}
	// Every operation gets at least a plain call by a caller its role admits,
	// so a new operation is covered the day it lands.
	for _, op := range env.ops {
		if !seeded[op.id] {
			f.Add(op.id, seedPrincipal(op), "", "", []byte(nil))
		}
	}
	f.Fuzz(func(t *testing.T, op string, principal int, params, query string, body []byte) {
		env.run(t, fuzzInput{op: op, principal: principal, params: params, query: query, body: body})
	})
}

type fuzzInput struct {
	op        string
	principal int
	params    string
	query     string
	body      []byte
}

type fuzzSeed struct {
	op     string
	p      int
	params string // path parameters, one per line, in path order; the rest take the fixture
	query  string
	body   string
}

// specOp is one operation of the embedded spec.
type specOp struct {
	id, method, path string
	item             *openapi3.PathItem
	op               *openapi3.Operation
	names            []string // path parameter names, in path order
	bodyCT           string   // the request content type to send; "" when the operation takes no body
}

// fuzzFixtures are the resources the valid inputs name. The fuzzer may
// delete any of them; ensureFixtures recreates them.
type fuzzFixtures struct {
	tenant, deployment, object string
	epoch                      int64
}

type fuzzSpecEnv struct {
	e         *testEnv
	doc       *openapi3.T
	ops       []*specOp // sorted by operationId
	byID      map[string]*specOp
	h         http.Handler // Server.TailnetHandler over Server.Handler
	bundle    []byte       // the fixture deploy bundle
	bundleB64 string

	mu       sync.Mutex
	fx       fuzzFixtures
	objN     int
	requests int
	seen     map[string]bool           // "<op> <kind>" misses recorded
	stats    map[string]int            // misses by kind
	table    map[string]map[string]int // #970: "<op> <kind>" → "<status> <code>" → requests
}

func newFuzzSpecEnv(f *testing.F) *fuzzSpecEnv {
	doc, err := fuzzSpecDoc()
	if err != nil {
		f.Fatal(err)
	}
	env := &fuzzSpecEnv{doc: doc, ops: specOps(doc), byID: map[string]*specOp{},
		seen: map[string]bool{}, stats: map[string]int{}, table: map[string]map[string]int{}}
	for _, op := range env.ops {
		env.byID[op.id] = op
	}
	env.e = newTestEnvWith(f, func(c *Config) {
		// Nothing the fuzzer makes mgmt dial may leave the process: pushes to
		// hosts and tailnet webhooks fail at once, no image is mirrored.
		noTailnet := func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("fuzz: no tailnet")
		}
		c.TailnetDial, c.TailnetOnlyDial = noTailnet, noTailnet
		c.RegistryUpstream = func(string) *oci.Client {
			return &oci.Client{Base: "http://127.0.0.1:1", HTTP: &http.Client{Transport: fuzzNoNetwork{}}}
		}
		c.PushTimeout = 200 * time.Millisecond
	})
	srv := &Server{M: env.e.m, Self: SelfInfo{DNSName: "tw-mgmt.t.ts.net", Tailnet: "t.ts.net", NodeID: "nMGMT"}, Version: "0.0.0-fuzz"}
	env.h = srv.TailnetHandler(env.whois, srv.Handler())
	env.bundle = fuzzTar(map[string]string{"tailworks.jsonc": testTwJSONC, "wrangler.jsonc": queueWrangler, "dist/index.js": "export default {}"})
	env.bundleB64 = base64.StdEncoding.EncodeToString(env.bundle)
	env.ensureFixtures(f)
	return env
}

type fuzzNoNetwork struct{}

func (fuzzNoNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("fuzz: no network")
}

// fuzzSpecDoc is the embedded spec with the OCI registry (tag "registry", an
// external spec served by internal/registry) removed. Unlike v1.Spec, /mcp
// stays: it is hand-written but documented here, and in scope.
func fuzzSpecDoc() (*openapi3.T, error) {
	doc, err := openapi3.NewLoader().LoadFromData(api.OpenAPI)
	if err != nil {
		return nil, err
	}
	doc.Servers = nil
	for _, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if slices.Contains(op.Tags, "registry") {
				item.SetOperation(method, nil)
			}
		}
	}
	if err := doc.Validate(context.Background(), openapi3.DisableExamplesValidation()); err != nil {
		return nil, fmt.Errorf("openapi: %w", err)
	}
	return doc, nil
}

func specOps(doc *openapi3.T) []*specOp {
	var ops []*specOp
	for p, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			so := &specOp{id: op.OperationID, method: method, path: p, item: item, op: op}
			for _, seg := range strings.Split(p, "/") {
				if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
					so.names = append(so.names, seg[1:len(seg)-1])
				}
			}
			if rb := op.RequestBody; rb != nil && rb.Value != nil && len(rb.Value.Content) > 0 {
				cts := slices.Sorted(maps.Keys(rb.Value.Content))
				so.bodyCT = cts[0]
				for _, ct := range []string{"application/merge-patch+json", "application/json"} {
					if slices.Contains(cts, ct) {
						so.bodyCT = ct
						break
					}
				}
			}
			ops = append(ops, so)
		}
	}
	slices.SortFunc(ops, func(a, b *specOp) int { return strings.Compare(a.id, b.id) })
	return ops
}

// resolve maps the input's operation name to an operation: by operationId,
// or, for a name the spec doesn't have, by hash, so no input is wasted.
func (env *fuzzSpecEnv) resolve(name string) *specOp {
	if op, ok := env.byID[name]; ok {
		return op
	}
	h := fnv.New32a()
	h.Write([]byte(name))
	return env.ops[int(h.Sum32()%uint32(len(env.ops)))]
}

// seedPrincipal is a caller the operation's x-tw-role admits.
func seedPrincipal(op *specOp) int {
	role, _ := op.op.Extensions["x-tw-role"].(string)
	if strings.Contains(role, "admin") || role == "any" {
		return fpAdmin
	}
	if strings.Contains(role, "host") {
		return fpHost
	}
	return fpAdmin
}

// authorizedFor says whether the operation's role admits the caller, for
// the #970 table (a refusal by the role gate says nothing about patterns).
func authorizedFor(p int, op *specOp) bool {
	role, _ := op.op.Extensions["x-tw-role"].(string)
	switch p {
	case fpLocal:
		return true
	case fpAdmin:
		return strings.Contains(role, "admin") || role == "any"
	case fpHost:
		return strings.Contains(role, "host") || role == "any"
	}
	return false
}

func (env *fuzzSpecEnv) whois(_ context.Context, addr string) (WhoIsInfo, error) {
	var p int
	for p = range fuzzPrincipals {
		if fuzzAddr(p) == addr {
			break
		}
	}
	switch p {
	case fpLocal:
		return WhoIsInfo{NodeID: "nMGMT", Tags: []string{MgmtTag}, Login: "tagged-devices", Name: "tw-mgmt.t.ts.net"}, nil
	case fpAdmin:
		return WhoIsInfo{NodeID: "nADM", Login: "alice@example.com", Caps: []string{AdminCap}}, nil
	case fpHost:
		return WhoIsInfo{NodeID: "nHOST1", Tags: []string{HostTag}, Login: "tagged-devices", Name: "tw-host-h1.t.ts.net"}, nil
	case fpTenantAdmin:
		fx := env.snapshot()
		v, _ := json.Marshal(map[string]any{"tenants": []string{fx.tenant}, "actions": TenantActions})
		return WhoIsInfo{NodeID: "nTA", Name: "pat.t.ts.net.", Login: "pat@example.com", Caps: []string{TenantAdminCap},
			CapValues: map[string][]json.RawMessage{TenantAdminCap: {v}}}, nil
	case fpMCP:
		return WhoIsInfo{NodeID: "nMCP", Login: "bot@example.com", Caps: []string{MCPCap}}, nil
	case fpUser:
		return WhoIsInfo{NodeID: "nEVE", Login: "eve@example.com"}, nil
	case fpHostUnregistered:
		return WhoIsInfo{NodeID: "nHOST9", Tags: []string{HostTag}, Login: "tagged-devices", Name: "tw-host-h9.t.ts.net"}, nil
	}
	return WhoIsInfo{}, errors.New("no such peer")
}

func (env *fuzzSpecEnv) snapshot() fuzzFixtures {
	env.mu.Lock()
	defer env.mu.Unlock()
	return env.fx
}

func (env *fuzzSpecEnv) setFixtures(fn func(*fuzzFixtures)) {
	env.mu.Lock()
	defer env.mu.Unlock()
	fn(&env.fx)
}

// subst replaces the fixture tokens in an input.
func (env *fuzzSpecEnv) subst(fx fuzzFixtures, s string) string {
	if !strings.Contains(s, "{") {
		return s
	}
	return strings.NewReplacer(
		"{tenant}", fx.tenant,
		"{deployment}", fx.deployment,
		"{object}", fx.object,
		"{epoch}", strconv.FormatInt(fx.epoch, 10),
		"{volume}", fx.tenant+":support",
		"{bundle}", env.bundleB64,
		"{keyfile}", env.e.keyFile,
	).Replace(s)
}

// paramDefault is the fixture's value for a path parameter of p.
func (fx fuzzFixtures) paramDefault(p, name string) string {
	switch name {
	case "id":
		switch {
		case strings.HasPrefix(p, "/v1/tenants/"):
			return fx.tenant
		case strings.HasPrefix(p, "/v1/hosts/"):
			return "h1"
		case strings.HasPrefix(p, "/v1/deployments/"):
			return fx.deployment
		case strings.HasPrefix(p, "/v1/objects/"):
			return fx.object
		case strings.HasPrefix(p, "/v1/volumes/"):
			return fx.tenant + ":support"
		case strings.HasPrefix(p, "/v1/container-reservations/"):
			return "cr-none"
		case strings.HasPrefix(p, "/v1/images/public/"):
			return "pi-none"
		case strings.HasPrefix(p, "/v1/upgrades/"):
			return "up-none"
		}
	case "workload":
		return "support"
	case "kind":
		return "kv"
	case "name":
		switch {
		case strings.Contains(p, "/secrets/"):
			return "API_KEY"
		case strings.Contains(p, "/d1/"):
			return "db"
		case strings.Contains(p, "/stores/"):
			return "sessions"
		case strings.Contains(p, "/public-names/"):
			return "support"
		case strings.Contains(p, "/artifacts/"):
			return "SHA256SUMS"
		}
	case "queue":
		return "jobs"
	case "workflow":
		return "Flow"
	case "instance":
		return "inst-1"
	case "binding":
		return "SVC"
	case "stableNodeID":
		return "nNEW"
	case "version":
		return "0.0.1"
	}
	return "x"
}

// call serves one well-formed request as principal p (fixtures, not the
// fuzzed path) and returns the status and body.
func (env *fuzzSpecEnv) call(p int, method, target string, body any) (int, []byte) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, "http://tw-mgmt.t.ts.net"+target, rd)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
		if method == http.MethodPatch {
			r.Header.Set("Content-Type", "application/merge-patch+json")
		}
	}
	r.RemoteAddr = fuzzAddr(p)
	w := httptest.NewRecorder()
	env.h.ServeHTTP(w, r)
	return w.Code, w.Body.Bytes()
}

// safeWebhook is the only webhook the harness lets a tenant keep: a tailnet
// name, so delivery takes the tailnet path (Config.TailnetOnlyDial), which
// fails at once: there is no tailnet resolver (webhook_dial.go).
var safeWebhook = map[string]any{"webhook": map[string]any{"url": "http://hooks.t.ts.net/fuzz"}}

// ensureFixtures makes the fixtures exist (again): the fuzzer can delete any
// of them through the API it fuzzes. Called once at the start and after every
// mutation that succeeded. Failures are logged, not fatal: the oracle does
// not depend on them, only the valid inputs' coverage does.
func (env *fuzzSpecEnv) ensureFixtures(t testing.TB) {
	const tn = "tn-fuzz"
	if st, _ := env.call(fpLocal, "GET", "/v1/tenants/"+tn, nil); st != 200 {
		if st, b := env.call(fpLocal, "POST", "/v1/tenants", map[string]any{"tenantID": tn, "tailnet": "t.ts.net", "mintMode": "oauth", "oauthClientFile": env.e.keyFile}); st != 201 {
			t.Logf("fixtures: create tenant: %d %s", st, clipBytes(b))
		}
	}
	env.setFixtures(func(fx *fuzzFixtures) { fx.tenant = tn })
	// h1, bound to the host principal's node (TestTailnetAuth's flow). The
	// probe is its own record, not /v1/whoami, which an unregistered host
	// may call.
	var host struct {
		CapacityNodes int      `json:"capacityNodes"`
		Tiers         []string `json:"tiers"`
	}
	registration := map[string]any{"capacityNodes": 100, "tiers": []string{"process"}}
	switch st, b := env.call(fpHost, "GET", "/v1/hosts/h1", nil); {
	case st != 200:
		env.call(fpAdmin, "DELETE", "/v1/hosts/h1", nil) // a stale pending record, or one another node took
		_, b := env.call(fpAdmin, "POST", "/v1/hosts", map[string]any{"hostID": "h1", "tenantID": tn})
		var hj struct {
			RegistrationSecret string `json:"registrationSecret"`
		}
		json.Unmarshal(b, &hj)
		registration["registrationSecret"] = hj.RegistrationSecret
		if st, b := env.call(fpHost, "PUT", "/v1/hosts/h1", registration); st/100 != 2 {
			t.Logf("fixtures: register h1: %d %s", st, clipBytes(b))
		}
	case json.Unmarshal(b, &host) != nil || host.CapacityNodes < 1 || !slices.Contains(host.Tiers, "process"):
		// A fuzzed registration replaced the capacity or the tiers (the
		// handler takes a registration without them). A bound host
		// re-registers without the secret.
		env.call(fpHost, "PUT", "/v1/hosts/h1", registration)
	}
	env.call(fpHost, "PUT", "/v1/hosts/h1/status", map[string]any{"liveNodes": 0, "leases": []any{}})
	env.call(fpAdmin, "DELETE", "/v1/hosts/h1/cordon", nil)
	// The latest deployment of workload support.
	var page struct {
		Items []struct {
			DeploymentID string `json:"deploymentID"`
			Epoch        int64  `json:"epoch"`
		} `json:"items"`
	}
	_, b := env.call(fpAdmin, "GET", "/v1/deployments?tenant="+tn+"&workload=support&latest=true", nil)
	json.Unmarshal(b, &page)
	if len(page.Items) == 0 {
		st, b := env.call(fpAdmin, "POST", "/v1/deployments", map[string]any{"tenantID": tn, "workload": "support", "bundle": env.bundle})
		var dep DeployResponse
		if st/100 != 2 {
			t.Logf("fixtures: deploy: %d %s", st, clipBytes(b))
		} else if json.Unmarshal(b, &dep) == nil {
			page.Items = append(page.Items, struct {
				DeploymentID string `json:"deploymentID"`
				Epoch        int64  `json:"epoch"`
			}{dep.DeploymentID, dep.Epoch})
		}
	}
	if len(page.Items) > 0 {
		env.setFixtures(func(fx *fuzzFixtures) { fx.deployment, fx.epoch = page.Items[0].DeploymentID, page.Items[0].Epoch })
	}
	// A ready object of SupportAgent.
	fx := env.snapshot()
	alive := false
	if fx.object != "" {
		st, _ := env.call(fpAdmin, "GET", "/v1/objects/"+fx.object, nil)
		alive = st == 200
	}
	if !alive {
		env.mu.Lock()
		env.objN++
		name := fmt.Sprintf("fz%d", env.objN)
		env.mu.Unlock()
		st, b := env.call(fpHost, "POST", "/v1/objects", map[string]any{"tenantID": tn, "namespace": "SupportAgent", "objectName": name})
		var o CreateObjectResponse
		if st/100 != 2 || json.Unmarshal(b, &o) != nil || o.ObjectID == "" {
			t.Logf("fixtures: create object: %d %s", st, clipBytes(b))
		} else {
			env.call(fpHost, "POST", "/v1/objects/"+o.ObjectID+"/credentials?epoch="+strconv.FormatInt(fx.epoch, 10)+"&wait=0", nil)
			env.call(fpHost, "PATCH", "/v1/objects/"+o.ObjectID, map[string]any{"status": "ready", "epoch": fx.epoch, "nodeID": name, "stableNodeID": "n" + name, "magicDNS": o.ObjectID + ".t.ts.net"})
			env.setFixtures(func(fx *fuzzFixtures) { fx.object = o.ObjectID })
		}
	}
	// Data the valid inputs read: idempotent PUTs.
	base := "/v1/tenants/" + tn + "/workloads/support"
	env.call(fpAdmin, "PUT", "/v1/tenants/"+tn+"/queues/jobs", nil)
	env.call(fpAdmin, "PUT", base+"/stores/kv/sessions", nil)
	env.call(fpAdmin, "PUT", base+"/secrets/API_KEY", map[string]any{"value": "s3cret"})
	env.call(fpAdmin, "PUT", "/v1/tenants/"+tn+"/notifications", safeWebhook)
}

// run is one fuzz iteration.
func (env *fuzzSpecEnv) run(t *testing.T, in fuzzInput) {
	op := env.resolve(in.op)
	pi := in.principal % len(fuzzPrincipals)
	if pi < 0 {
		pi += len(fuzzPrincipals)
	}
	in.principal = pi
	if len(in.body) > 64<<10 || len(in.params)+len(in.query) > 4<<10 {
		return // keep an iteration cheap; the limits that matter are the server's
	}
	fx := env.snapshot()

	// The path: each parameter from the input (one per line), or the fixture.
	var segs []string
	if in.params != "" {
		segs = strings.Split(in.params, "\n")
	}
	target := op.path
	pathParams := map[string]string{}
	for i, name := range op.names {
		raw := fx.paramDefault(op.path, name)
		if i < len(segs) {
			raw = env.subst(fx, segs[i])
		}
		target = strings.Replace(target, "{"+name+"}", raw, 1)
		v, err := url.PathUnescape(raw)
		if err != nil {
			v = raw // as the mux binds it (pathparams.go)
		}
		pathParams[name] = v
	}
	if q := env.subst(fx, in.query); q != "" {
		target += "?" + q
	}
	// What no HTTP server delivers to a handler is out of scope.
	if len(target) > 8<<10 || strings.ContainsAny(target, " \t\r\n") {
		return
	}
	u, err := url.ParseRequestURI(target)
	if err != nil {
		return
	}
	var body []byte
	if op.bodyCT != "" {
		body = []byte(env.subst(fx, string(in.body)))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	mk := func() *http.Request {
		r := &http.Request{Method: op.method, URL: u, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
			Header: http.Header{}, Host: "tw-mgmt.t.ts.net", RemoteAddr: fuzzAddr(pi), RequestURI: target, Body: http.NoBody}
		if op.bodyCT != "" {
			r.Body = io.NopCloser(bytes.NewReader(body))
			r.ContentLength = int64(len(body))
			r.Header.Set("Content-Type", op.bodyCT)
		}
		return r.WithContext(ctx)
	}

	// The spec's verdict on the request.
	rin := &openapi3filter.RequestValidationInput{
		Request:    mk(),
		PathParams: pathParams,
		Route:      &routers.Route{Spec: env.doc, Path: op.path, PathItem: op.item, Method: op.method, Operation: op.op},
		Options:    &openapi3filter.Options{AuthenticationFunc: fuzzAuthOK, MultiError: true},
	}
	kinds := reqKinds(openapi3filter.ValidateRequest(ctx, rin))

	// The server's.
	w := httptest.NewRecorder()
	start := time.Now()
	env.h.ServeHTTP(w, mk())
	took := time.Since(start)
	res := w.Result()
	rb, _ := io.ReadAll(res.Body)
	status := res.StatusCode
	env.mu.Lock()
	env.requests++
	env.mu.Unlock()
	if took > 2*time.Second {
		t.Logf("slow: %s %s as %s took %v", op.method, target, fuzzPrincipals[pi], took)
	}
	if op.id == "TestTenantNotifications" || (op.id == "PutTenantNotifications" && status/100 == 2) {
		// Whatever webhook the fuzzer stored, only the tailnet one stays, so
		// no delivery (this test, or a later event) leaves the process.
		env.call(fpLocal, "PUT", "/v1/tenants/"+url.PathEscape(pathParams["id"])+"/notifications", safeWebhook)
	}

	esc := u.EscapedPath()
	canonical := path.Clean(esc) == esc
	listed := op.op.Responses.Status(status) != nil
	hasDefault := op.op.Responses.Default() != nil
	answer := fmt.Sprintf("%d %s", status, errCodeOf(rb))
	switch {
	case status == http.StatusTemporaryRedirect:
		if canonical {
			env.miss(t, op, in, "redirect", answer+" for a canonical path")
		}
		// The mux redirected a non-canonical path; no handler ran, and the
		// body is Go's HTML. The request-side oracle still counts it below.
	case status >= 500:
		// mgmt proxies logs, D1 queries and approval decisions to the
		// workload's host, and the fixture host has no push URL, so those
		// answer the 502 host_unavailable their operations list (#1045).
		if !listed {
			env.miss(t, op, in, "server-error", answer+": "+clipBytes(rb))
		}
	case status/100 == 2 || status/100 == 3:
		if !listed {
			env.miss(t, op, in, "status-unlisted", answer)
		}
	default:
		if !listed && !hasDefault && !fuzzGenericStatus[status] {
			env.miss(t, op, in, "status-unlisted", answer)
		}
	}
	if status != http.StatusTemporaryRedirect && (listed || hasDefault) {
		out := &openapi3filter.ResponseValidationInput{RequestValidationInput: rin, Status: status, Header: res.Header,
			Options: &openapi3filter.Options{IncludeResponseStatus: true, MultiError: true}}
		out.SetBodyBytes(rb)
		if err := openapi3filter.ValidateResponse(ctx, out); err != nil {
			if knownSpecGap(err) {
				t.Logf("spec gap (known): %s %s: %v", op.method, target, err)
			} else {
				env.miss(t, op, in, "response-schema", answer+": "+clipString(err.Error()))
			}
		}
	}
	// A request the spec forbids must be refused.
	for _, k := range kinds {
		if _, exempt := specBodyExempt[op.id]; exempt && strings.HasPrefix(k, "body:") {
			continue // the handler alone checks this body (validate_requests.go)
		}
		switch {
		case status/100 == 2:
			env.miss(t, op, in, "accepted:"+k, answer+" for a request the spec refuses ("+k+")")
		case status/100 == 4, status == http.StatusTemporaryRedirect:
			env.tally(op, pi, k, answer)
		}
	}
	if op.method != http.MethodGet && status/100 == 2 {
		env.ensureFixtures(t)
	}
}

func fuzzAuthOK(context.Context, *openapi3filter.AuthenticationInput) error { return nil }

// reqKinds names each way the request breaks the spec: "<in>:<name>:<field>"
// for a parameter (in = path, query, header; field = the schema keyword that
// failed: pattern, enum, minimum, type, …, or required, decode) and
// "body:<field>" for the body (required, type, additionalProperties, pattern,
// content-type, decode, …). Nil for a request the spec accepts.
func reqKinds(err error) []string {
	var out []string
	for _, e := range flattenErrs(err) {
		re, ok := e.(*openapi3filter.RequestError)
		if !ok {
			if _, sec := e.(*openapi3filter.SecurityRequirementsError); sec {
				continue // never: fuzzAuthOK
			}
			out = append(out, "request:"+schemaField(e))
			continue
		}
		where := "body"
		if re.Parameter != nil {
			where = re.Parameter.In + ":" + re.Parameter.Name
		}
		inner := flattenErrs(re.Err)
		if len(inner) == 0 {
			out = append(out, where+":"+reasonField(re.Reason))
		}
		for _, ie := range inner {
			out = append(out, where+":"+schemaField(ie))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func flattenErrs(err error) []error {
	switch e := err.(type) {
	case nil:
		return nil
	case openapi3.MultiError:
		var out []error
		for _, x := range e {
			out = append(out, flattenErrs(x)...)
		}
		return out
	}
	return []error{err}
}

func schemaField(err error) string {
	var se *openapi3.SchemaError
	if errors.As(err, &se) {
		if se.SchemaField != "" {
			return se.SchemaField
		}
		return "schema"
	}
	var pe *openapi3filter.ParseError
	if errors.As(err, &pe) {
		return "decode"
	}
	switch {
	case errors.Is(err, openapi3filter.ErrInvalidRequired):
		return "required"
	case errors.Is(err, openapi3filter.ErrInvalidEmptyValue):
		return "empty"
	}
	return reasonField(err.Error())
}

func reasonField(s string) string {
	switch {
	case strings.Contains(strings.ToLower(s), "content type"):
		return "content-type"
	case strings.Contains(s, "required"):
		return "required"
	}
	return "invalid"
}

func knownSpecGap(err error) bool {
	msg := err.Error()
	for _, g := range specGaps {
		if strings.Contains(msg, g) {
			return true
		}
	}
	return false
}

// errCodeOf is the typed error's code in a response body ("" otherwise).
func errCodeOf(b []byte) string {
	var e struct {
		Code string `json:"code"`
	}
	json.Unmarshal(b, &e)
	return e.Code
}

func clipBytes(b []byte) string { return clipString(string(b)) }

func clipString(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
}

// fuzzFixedMisses are the (operation, kind) misses whose fix has landed, with
// its issue: one of them again is a regression, fatal without
// TW_FUZZ_STRICT. Every "accepted" miss is one too (#970: the request
// validator in the serving path), without being listed.
var fuzzFixedMisses = map[string]string{
	"GetKVValue server-error": "#1046", // a non-kvwire entry appended to a kv store
}

// miss records a divergence from the spec, once per (operation, kind): logged
// by default so the seed run stays green while the fix is pending, fatal
// under TW_FUZZ_STRICT=1 (make fuzz) or when its fix has landed ("accepted",
// fuzzFixedMisses). With TW_FUZZ_MISSES=<dir> the first input of each
// (operation, kind) is written there as a corpus file.
func (env *fuzzSpecEnv) miss(t *testing.T, op *specOp, in fuzzInput, kind, detail string) {
	t.Helper()
	key := op.id + " " + kind
	env.mu.Lock()
	env.stats[kind]++
	first := !env.seen[key]
	env.seen[key] = true
	env.mu.Unlock()
	if dir := os.Getenv("TW_FUZZ_MISSES"); dir != "" && first {
		writeCorpusFile(dir, key, in)
	}
	msg := fmt.Sprintf("%s %s (%s) as %s: %s: %s", op.method, op.path, op.id, fuzzPrincipals[in.principal], kind, detail)
	issue := fuzzFixedMisses[key]
	if issue == "" && strings.HasPrefix(kind, "accepted:") {
		issue = "#970"
	}
	if issue != "" {
		t.Fatalf("%s (a regression of %s)", msg, issue)
	}
	if os.Getenv("TW_FUZZ_STRICT") != "" {
		t.Fatalf("%s", msg)
	}
	t.Logf("miss (logged; TW_FUZZ_STRICT=1 fails): %s", msg)
}

// tally counts, for the #970 table, what answered a spec-invalid request
// from a caller the operation admits.
func (env *fuzzSpecEnv) tally(op *specOp, p int, kind, answer string) {
	if !authorizedFor(p, op) {
		return
	}
	key := op.id + " " + kind
	env.mu.Lock()
	defer env.mu.Unlock()
	if env.table[key] == nil {
		env.table[key] = map[string]int{}
	}
	env.table[key][answer]++
}

func (env *fuzzSpecEnv) summary(f *testing.F) {
	env.mu.Lock()
	defer env.mu.Unlock()
	var sb strings.Builder
	fmt.Fprintf(&sb, "FuzzV1Spec: %d operations, %d requests", len(env.ops), env.requests)
	if len(env.stats) > 0 {
		sb.WriteString("; misses by kind:")
		for _, k := range slices.Sorted(maps.Keys(env.stats)) {
			fmt.Fprintf(&sb, " %s=%d", k, env.stats[k])
		}
	}
	if len(env.table) > 0 {
		sb.WriteString("\nspec-invalid requests from an admitted caller, by answer (#970; 400 bad_request = refused before the handler):")
		for _, k := range slices.Sorted(maps.Keys(env.table)) {
			fmt.Fprintf(&sb, "\n  %-56s", k)
			for _, a := range slices.Sorted(maps.Keys(env.table[k])) {
				fmt.Fprintf(&sb, " %s x%d", a, env.table[k][a])
			}
		}
	}
	f.Log(sb.String())
}

// writeCorpusFile writes in as a Go fuzz corpus entry named after the
// (operation, kind); the first writer wins, so a campaign's workers leave
// one file per class.
func writeCorpusFile(dir, key string, in fuzzInput) {
	os.MkdirAll(dir, 0o755)
	name := strings.NewReplacer(" ", "-", ":", "-", "/", "_").Replace(key)
	fh, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return
	}
	defer fh.Close()
	fmt.Fprintf(fh, "go test fuzz v1\nstring(%q)\nint(%d)\nstring(%q)\nstring(%q)\n[]byte(%q)\n", in.op, in.principal, in.params, in.query, in.body)
}

func fuzzTar(files map[string]string) []byte {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(files[name])), Typeflag: tar.TypeReg})
		tw.Write([]byte(files[name]))
	}
	tw.Close()
	return buf.Bytes()
}

// fuzzV1ValidSeeds: one call the spec accepts per operation family, by a
// caller the role admits, with the fixtures' values. Not every one succeeds
// (a rollback with nothing to roll back to is 409), but each is a request
// the spec allows, so its answer must be one the spec lists.
var fuzzV1ValidSeeds = []fuzzSeed{
	// tenants
	{"CreateTenant", fpAdmin, "", "", `{"tenantID":"tn-seed","tailnet":"seed.ts.net","mintMode":"oauth","oauthClientFile":"{keyfile}"}`},
	{"ListTenants", fpAdmin, "", "limit=5", ""},
	{"ListTenants", fpHost, "", "", ""},
	{"GetTenant", fpAdmin, "", "", ""},
	{"GetTenant", fpTenantAdmin, "", "", ""},
	{"UpdateTenant", fpAdmin, "", "", `{"maxObjects":5000}`},
	{"DeleteTenant", fpAdmin, "tn-none", "", ""},
	{"GetTenantUsage", fpAdmin, "", "", ""},
	{"PurgeTenantObjects", fpAdmin, "", "", ""},
	{"ForgetWorkload", fpAdmin, "{tenant}\nnosuch", "", ""},
	{"PurgeWorkloadStorage", fpAdmin, "{tenant}\nnosuch", "", ""},
	{"GetWorkloadLogs", fpAdmin, "", "n=5", ""},
	{"GetWorkloadLogs", fpAdmin, "", "source=requests&n=5", ""},
	{"ListApprovals", fpAdmin, "", "", ""},
	{"DecideApproval", fpAdmin, "", "", `{"decision":"approve"}`},
	{"GetTenantNotifications", fpAdmin, "", "", ""},
	{"PutTenantNotifications", fpAdmin, "", "", `{"webhook":{"url":"http://hooks.t.ts.net/fuzz"}}`},
	{"TestTenantNotifications", fpAdmin, "", "", ""},
	{"DeleteTenantNotifications", fpAdmin, "tn-none", "", ""},
	// deployments
	{"ListWorkloadDeployments", fpAdmin, "", "", ""},
	{"CreateRollback", fpAdmin, "", "dryRun=true", `{}`},
	{"ListWorkloadPreviews", fpAdmin, "", "", ""},
	{"CreatePromotion", fpAdmin, "", "dryRun=true", `{"preview":"p1"}`},
	{"ApplyWorkloadPolicy", fpAdmin, "", "dryRun=true", `{"bundle":"{bundle}"}`},
	{"GetWorkloadPublic", fpAdmin, "", "", ""},
	{"UpdateWorkloadPublic", fpAdmin, "", "", `{"exposed":false}`},
	{"ListPublicNames", fpAdmin, "", "", ""},
	{"ReleasePublicName", fpAdmin, "", "", ""},
	{"ListDeployments", fpAdmin, "", "tenant={tenant}&latest=true", ""},
	{"ListDeployments", fpTenantAdmin, "", "", ""},
	{"CreateDeployment", fpAdmin, "", "dryRun=true", `{"tenantID":"{tenant}","workload":"support","bundle":"{bundle}"}`},
	{"CreateDeployment", fpAdmin, "", "", `{"tenantID":"{tenant}","workload":"support","bundle":"{bundle}"}`},
	{"GetDeployment", fpAdmin, "", "", ""},
	{"GetDeployment", fpHost, "", "", ""},
	{"DeleteDeployment", fpAdmin, "dp-none", "", ""},
	{"GetDeploymentBundle", fpHost, "", "", ""},
	// secrets
	{"ListWorkloadSecrets", fpAdmin, "", "", ""},
	{"PutWorkloadSecret", fpAdmin, "", "", `{"value":"s3cret"}`},
	{"PutWorkloadSecret", fpTenantAdmin, "{tenant}\nsupport\nOTHER_KEY", "", `{"value":"v"}`},
	{"DeleteWorkloadSecret", fpAdmin, "{tenant}\nsupport\nOTHER_KEY", "", ""},
	{"CreateWorkloadSecretGrant", fpHost, "", "epoch={epoch}", ""},
	// stores
	{"ListDegradedStores", fpAdmin, "", "", ""},
	{"ListWorkloadStores", fpAdmin, "", "kind=kv", ""},
	{"GetWorkloadStore", fpAdmin, "", "", ""},
	{"PutWorkloadStore", fpAdmin, "", "", ""},
	{"DeleteWorkloadStore", fpAdmin, "{tenant}\nsupport\nkv\ntmp", "", ""},
	{"ReadStoreJournal", fpAdmin, "", "after=0&limit=10", ""},
	{"ReadStoreJournal", fpHost, "", "epoch={epoch}&after=0", ""},
	{"AppendStoreJournal", fpAdmin, "{tenant}\nsupport\nkv\nraw", "", `{"after":0,"entries":[{"ckey":"a","data":"aGVsbG8="}]}`},
	{"ReportStoreStatus", fpHost, "", "epoch={epoch}", `{"incarnation":"x","applied":0}`},
	{"RecoverStore", fpAdmin, "", "", ""},
	{"RejournalStore", fpAdmin, "", "", `{}`},
	{"RejournalStoreHost", fpHost, "", "epoch={epoch}", `{"phase":"begin"}`},
	{"RetireStoreJournal", fpHost, "", "epoch={epoch}", `{"after":0,"incarnation":"x"}`},
	{"RepairStore", fpAdmin, "", "", `{"skip":1}`},
	{"ListKVKeys", fpAdmin, "", "limit=10", ""},
	{"GetKVValue", fpAdmin, "", "key=a", ""},
	{"PutKVValue", fpAdmin, "", "key=a", `{"value":"v"}`},
	{"DeleteKVValue", fpAdmin, "", "key=zz", ""},
	{"ListR2Objects", fpAdmin, "{tenant}\nsupport\nblobs", "", ""},
	{"R2ReferencedBlobs", fpHost, "{tenant}\nsupport\nblobs", "", `{"ids":["0123456789abcdef0123456789abcdef"]}`},
	{"QueryD1", fpAdmin, "", "", `{"queries":[{"sql":"select 1"}]}`},
	{"ExportD1", fpAdmin, "", "", ""},
	// queues
	{"ListQueues", fpAdmin, "", "", ""},
	{"GetQueue", fpAdmin, "", "", ""},
	{"GetQueue", fpHost, "", "workload=support&epoch={epoch}", ""},
	{"PutQueue", fpAdmin, "", "", ""},
	{"DeleteQueue", fpAdmin, "{tenant}\ntmpq", "", ""},
	{"PurgeQueue", fpAdmin, "", "", ""},
	{"PeekQueueMessages", fpAdmin, "", "limit=5", ""},
	{"SendQueueMessages", fpAdmin, "", "", `{"messages":[{"body":"aGk=","contentType":"text"}]}`},
	{"SendQueueMessages", fpHost, "", "workload=support&epoch={epoch}", `{"messages":[{"body":"aGk=","contentType":"text"}]}`},
	{"PullQueueMessages", fpAdmin, "", "", `{"batchSize":1,"waitMs":0}`},
	{"AckQueueMessages", fpAdmin, "", "", `{"acks":[]}`},
	// telemetry and service bindings
	{"CreateTelemetryGrant", fpHost, "", "epoch={epoch}", ""},
	{"GetTenantTelemetry", fpAdmin, "", "", ""},
	{"PutTenantTelemetry", fpAdmin, "", "", `{"otlp":{"endpoint":"http://otel:4318"}}`},
	{"DeleteTenantTelemetry", fpAdmin, "tn-none", "", ""},
	{"GetServiceBindingTarget", fpHost, "", "epoch={epoch}", ""},
	// hosts
	{"CreateHost", fpAdmin, "", "", `{"hostID":"h-seed","tenantID":"{tenant}"}`},
	{"ListHosts", fpAdmin, "", "live=true", ""},
	{"RegisterHost", fpHost, "", "", `{"capacityNodes":100,"tiers":["process"]}`},
	{"GetHost", fpAdmin, "", "", ""},
	{"GetHost", fpHost, "", "", ""},
	{"DeleteHost", fpAdmin, "h-none", "", ""},
	{"ReportHostStatus", fpHost, "", "", `{"liveNodes":0,"leases":[]}`},
	{"CordonHost", fpAdmin, "h-none", "", ""},
	{"UncordonHost", fpAdmin, "", "", ""},
	{"DrainHost", fpAdmin, "", "", `{"dryRun":true}`},
	{"ReportHostPaths", fpHost, "", "", `{"tenants":[]}`},
	{"GetHostSandboxDeny", fpHost, "", "", ""},
	{"ListHostAssignments", fpHost, "", "", ""},
	// objects and credentials
	{"ListObjects", fpAdmin, "", "tenant={tenant}", ""},
	{"ListObjects", fpHost, "", "", ""},
	{"CreateObject", fpHost, "", "", `{"tenantID":"{tenant}","namespace":"SupportAgent","objectName":"seed"}`},
	{"GetObject", fpAdmin, "", "", ""},
	{"UpdateObject", fpHost, "", "", `{"status":"ready","epoch":{epoch},"nodeID":"7","stableNodeID":"nSEED","magicDNS":"{object}.t.ts.net"}`},
	{"DeleteObject", fpAdmin, "obj-none", "reason=seed", ""},
	{"CreateObjectCredential", fpHost, "", "epoch={epoch}&wait=0", ""},
	{"GetCertificate", fpHost, "", "tenant={tenant}", ""},
	// audit
	{"AppendAudit", fpHost, "", "", `{"records":[]}`},
	{"ListAudit", fpAdmin, "", "limit=5&order=desc", ""},
	{"GetAuditVerification", fpAdmin, "", "", ""},
	// volumes, containers, images
	{"CreateVolumeKeyGrant", fpHost, "", "epoch={epoch}", ""},
	{"CreateContainerReservation", fpHost, "", "", `{"tenantID":"{tenant}","workload":"support","class":"Sandbox","object":"a","epoch":{epoch},"resources":{"vcpu":0.0625,"memMiB":256,"diskMiB":2000}}`},
	{"ListContainerReservations", fpHost, "", "", ""},
	{"DeleteContainerReservation", fpAdmin, "", "", ""},
	{"ListPublicImages", fpAdmin, "", "", ""},
	{"CreatePublicImage", fpAdmin, "", "", `{"ref":"upstream.test/base:3"}`},
	{"DeletePublicImage", fpAdmin, "", "", ""},
	{"ListImageAliases", fpHost, "", "", ""},
	// mcp
	{"MCPRequest", fpAdmin, "", "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`},
	{"MCPRequest", fpMCP, "", "", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`},
	{"MCPRequest", fpMCP, "", "", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"whoami","arguments":{}}}`},
	{"MCPRequest", fpAdmin, "", "", `{"jsonrpc":"2.0","id":4,"method":"ping"}`},
	{"MCPRequest", fpAdmin, "", "", `{"jsonrpc":"2.0","method":"notifications/initialized"}`},
	{"MCPStream", fpAdmin, "", "", ""},
	// operational, releases, upgrades
	{"GetHealthz", fpHost, "", "", ""},
	{"WhoAmI", fpTenantAdmin, "", "", ""},
	{"GetStatus", fpAdmin, "", "", ""},
	{"CreateDeviceDeleteRun", fpAdmin, "", "", ""},
	{"ListReleases", fpAdmin, "", "", ""},
	{"ImportReleases", fpAdmin, "", "", `{"entries":[]}`},
	{"GetReleaseArtifact", fpHost, "", "", ""},
	{"PutReleaseArtifact", fpAdmin, "", "", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef  tailworks-0.0.1-linux-amd64.tar.gz\n"},
	{"ListUpgrades", fpAdmin, "", "", ""},
	{"CreateUpgrade", fpAdmin, "", "", `{"to":"0.0.1","dryRun":true}`},
	{"GetUpgrade", fpAdmin, "", "", ""},
	{"ActOnUpgrade", fpAdmin, "", "", `{"action":"pause"}`},
}

// fuzzV1ShapeSeeds are requests the spec refuses: the path segments of #959
// and #986 (an encoded slash or dot-dot inside one segment, which the mux
// binds as is), parameters outside their pattern, enum or bounds, bodies
// outside their schema, and callers the gates refuse. "\n" alone is a
// present, empty first segment.
var fuzzV1ShapeSeeds = []fuzzSeed{
	// path segments
	{"GetTenant", fpAdmin, "..%2F", "", ""},
	{"GetTenant", fpAdmin, "%2e%2e", "", ""},
	{"GetTenant", fpAdmin, "a%2Fb", "", ""},
	{"GetTenant", fpAdmin, "..%2F..%2Fetc%2Fpasswd", "", ""},
	{"GetTenant", fpAdmin, "%2e%2e%2fhosts", "", ""},
	{"GetTenant", fpAdmin, "..", "", ""},
	{"GetTenant", fpAdmin, "\n", "", ""},
	{"GetTenant", fpAdmin, "x%00y", "", ""},
	{"GetTenant", fpAdmin, "x%zz", "", ""},
	{"GetTenant", fpAdmin, strings.Repeat("a", 70), "", ""},
	{"GetTenant", fpAdmin, "%C3%BCber", "", ""},
	{"GetTenant", fpAdmin, "x%3Fy=1", "", ""},
	{"GetTenant", fpAdmin, "x?y=1", "", ""},
	{"GetTenant", fpAdmin, "x#frag", "", ""},
	// The webhook reset puts this id back into a URL (#1182). The saved input
	// ebb1ff1ac65d9038 is the same request, but it reaches this operation by
	// hash, so a new operation can move it.
	{"TestTenantNotifications", fpAdmin, "%00", "", ""},
	{"GetHost", fpHost, "..%2Fh1", "", ""},
	{"GetHost", fpHost, "h1%2F..%2Fh2", "", ""},
	{"GetHost", fpAdmin, "h1%2Fx", "", ""},
	{"ReportHostStatus", fpHost, "h1%2F", "", `{"liveNodes":0,"leases":[]}`},
	{"GetObject", fpAdmin, "%2e%2e%2f%2e%2e", "", ""},
	{"GetDeployment", fpHost, "dp%2F..", "", ""},
	{"GetDeploymentBundle", fpHost, "..%2F..%2F{deployment}", "", ""},
	{"GetReleaseArtifact", fpHost, "..%2F..\nSHA256SUMS", "", ""},
	{"GetReleaseArtifact", fpHost, "0.0.1\n..%2F..%2Fmgmt.db", "", ""},
	{"GetReleaseArtifact", fpAdmin, "1.0.0\ntailworks-1.0.0-linux-amd64.tar.gz%2F..", "", ""},
	{"PutReleaseArtifact", fpAdmin, "0.0.1%2F..\nSHA256SUMS", "", "x\n"},
	{"GetWorkloadStore", fpAdmin, "{tenant}\nsupport\nKV\nsessions", "", ""},
	{"GetWorkloadStore", fpAdmin, "{tenant}\nsupport\nkv%2F..\nsessions", "", ""},
	{"GetWorkloadStore", fpAdmin, "{tenant}\nSupport\nkv\nsessions", "", ""},
	{"PutWorkloadStore", fpAdmin, "{tenant}\nsupport\nk-v\nsessions", "", ""},
	{"PutWorkloadSecret", fpAdmin, "{tenant}\nsupport\n1abc", "", `{"value":"v"}`},
	{"PutWorkloadSecret", fpAdmin, "{tenant}\nsupport\na-b", "", `{"value":"v"}`},
	{"GetQueue", fpAdmin, "{tenant}\nJobs", "", ""},
	{"GetQueue", fpAdmin, "{tenant}\n-jobs", "", ""},
	{"GetQueue", fpHost, "", "workload=Support&epoch={epoch}", ""},
	{"DecideApproval", fpAdmin, "{tenant}\nsupport\nFlow%2F..\ninst", "", `{"decision":"approve"}`},
	{"GetServiceBindingTarget", fpHost, "{tenant}\nsupport\n1SVC", "epoch={epoch}", ""},
	{"CreateVolumeKeyGrant", fpHost, "{tenant}", "epoch={epoch}", ""},
	{"CreateVolumeKeyGrant", fpHost, "{tenant}:Support", "epoch={epoch}", ""},
	{"ReleasePublicName", fpAdmin, "{tenant}\nUPPER", "", ""},
	{"GetWorkloadPublic", fpAdmin, "{tenant}\nSupport", "", ""},
	{"GetWorkloadPublic", fpAdmin, "{tenant}\nno-such-workload", "", ""},
	{"DeletePublicImage", fpAdmin, "..%2Fx", "", ""},
	{"DeleteContainerReservation", fpHost, "cr%2F..", "", ""},
	// query parameters
	{"ListTenants", fpAdmin, "", "limit=0", ""},
	{"ListTenants", fpAdmin, "", "limit=501", ""},
	{"ListTenants", fpAdmin, "", "limit=abc", ""},
	{"ListTenants", fpAdmin, "", "limit=1&limit=2", ""},
	{"ListTenants", fpAdmin, "", "cursor=" + strings.Repeat("a", 513), ""},
	{"ListAudit", fpAdmin, "", "order=sideways", ""},
	{"ListAudit", fpAdmin, "", "kind=bogus", ""},
	{"ListAudit", fpAdmin, "", "since=yesterday", ""},
	{"ListObjects", fpAdmin, "", "state=bogus", ""},
	{"CreateObjectCredential", fpHost, "", "", ""},
	{"CreateObjectCredential", fpHost, "", "epoch=0", ""},
	{"CreateObjectCredential", fpHost, "", "epoch=-1&wait=0", ""},
	{"CreateObjectCredential", fpHost, "", "epoch=abc", ""},
	{"CreateObjectCredential", fpHost, "", "epoch={epoch}&wait=99", ""},
	{"CreateObjectCredential", fpHost, "", "epoch={epoch}&reason=because", ""},
	{"GetWorkloadLogs", fpAdmin, "", "n=0", ""},
	{"GetWorkloadLogs", fpAdmin, "", "status=99", ""},
	{"GetWorkloadLogs", fpAdmin, "", "status=6xx&source=requests", ""},
	{"GetWorkloadLogs", fpAdmin, "", "source=syslog", ""},
	{"GetWorkloadLogs", fpAdmin, "", "object=" + strings.Repeat("o", 257), ""},
	{"GetKVValue", fpAdmin, "", "", ""},
	{"GetKVValue", fpAdmin, "", "key=" + strings.Repeat("k", 513), ""},
	{"ListKVKeys", fpAdmin, "", "limit=0", ""},
	{"PeekQueueMessages", fpAdmin, "", "limit=1000", ""},
	{"ReadStoreJournal", fpAdmin, "", "after=-1", ""},
	{"GetCertificate", fpHost, "", "", ""},
	{"DeleteObject", fpAdmin, "", "reason=" + strings.Repeat("r", 201), ""},
	{"CreateDeployment", fpAdmin, "", "dryRun=maybe", `{"tenantID":"{tenant}","workload":"support","bundle":"{bundle}"}`},
	// bodies
	{"CreateTenant", fpAdmin, "", "", `{}`},
	{"CreateTenant", fpAdmin, "", "", `{"tailnet":"x.ts.net","mintMode":"bogus"}`},
	{"CreateTenant", fpAdmin, "", "", `{"tailnet":1,"mintMode":"oauth"}`},
	{"CreateTenant", fpAdmin, "", "", `{"tailnet":"x1.ts.net","mintMode":"oauth","oauthClientFile":"{keyfile}","extra":1}`},
	{"CreateTenant", fpAdmin, "", "", `{"tailnet":"x2.ts.net","mintMode":"oauth","oauthClientFile":"{keyfile}","maxObjects":-5}`},
	{"CreateTenant", fpAdmin, "", "", `{"tailnet":"x3.ts.net","mintMode":"oauth","oauthClientFile":"{keyfile}","registrationsPerMinute":-1}`},
	{"CreateTenant", fpAdmin, "", "", `[]`},
	{"CreateTenant", fpAdmin, "", "", `null`},
	{"CreateTenant", fpAdmin, "", "", `"s"`},
	{"CreateTenant", fpAdmin, "", "", `{`},
	{"CreateTenant", fpAdmin, "", "", ``},
	{"UpdateTenant", fpAdmin, "", "", `{"tailnet":"other.ts.net"}`},
	{"UpdateTenant", fpAdmin, "", "", `{"tier":"mainframe"}`},
	{"UpdateTenant", fpAdmin, "", "", ``},
	{"CreateHost", fpAdmin, "", "", `{"hostID":"../x"}`},
	{"CreateHost", fpAdmin, "", "", `{"hostID":"h1","tiers":"process"}`},
	{"CreateHost", fpAdmin, "", "", `{"hostID":"h-case","tenAntID":"{tenant}"}`},
	{"RegisterHost", fpHost, "", "", `{"capacityNodes":-1,"tiers":["process"]}`},
	{"RegisterHost", fpHost, "", "", `{"capacityNodes":"5","tiers":["process"]}`},
	{"RegisterHost", fpHost, "", "", `{"capacityNodes":1,"tiers":["process"],"os":"plan9"}`},
	{"RegisterHost", fpHost, "", "", `{"capacityNodes":1,"tiers":["process"],"bogus":1}`},
	{"RegisterHost", fpHost, "", "", `{"capacityNodes":1}`},
	{"RegisterHost", fpHost, "", "", `{"capacityNodes":1,"tiers":[]}`},
	{"ReportHostStatus", fpHost, "", "", `{}`},
	{"ReportHostStatus", fpHost, "", "", `{"liveNodes":-1,"leases":[]}`},
	{"ReportHostStatus", fpHost, "", "", `{"liveNodes":0,"leases":[],"bogus":1}`},
	{"ReportHostStatus", fpHost, "", "", `{"LiveNodes":0,"Leases":[]}`},
	{"ReportHostPaths", fpHost, "", "", `{"tenants":[],"bogus":1}`},
	{"ApplyWorkloadPolicy", fpAdmin, "", "", `{"Bundle":"{bundle}"}`},
	{"ApplyWorkloadPolicy", fpAdmin, "", "", `{"bundle":"{bundle}","bogus":1}`},
	{"ApplyWorkloadPolicy", fpAdmin, "", "", ``},
	{"CreateDeployment", fpAdmin, "", "", `{"tenantID":"{tenant}","workload":"UPPER","bundle":"{bundle}"}`},
	{"CreateDeployment", fpAdmin, "", "dryRun=true", `{"tenAntID":"{tenant}","workload":"support","bundle":"{bundle}"}`},
	{"CreateDeployment", fpAdmin, "", "", `{"tenantID":"{tenant}","workload":"support","bundle":"{bundle}","previewAlias":"Bad_Alias"}`},
	{"CreateDeployment", fpAdmin, "", "", `{"tenantID":"{tenant}","workload":"support","bundle":"not base64!"}`},
	{"CreateObject", fpHost, "", "", `{"tenantID":"{tenant}","namespace":"SupportAgent","objectName":"fz","epoch":0}`},
	{"CreateObject", fpHost, "", "", `{"tenantID":"{tenant}","namespace":"SupportAgent","objectName":"fz","bogus":1}`},
	{"CreateObject", fpHost, "", "", `{"tenantID":"{tenant}","namespace":"SupportAgent"}`},
	{"UpdateObject", fpHost, "", "", `{"status":"pending"}`},
	{"UpdateObject", fpHost, "", "", `{"ttl":"10m"}`},
	{"PutWorkloadSecret", fpAdmin, "", "", `{"value":1}`},
	{"PutWorkloadSecret", fpAdmin, "", "", `{"value":"x","extra":true}`},
	{"PutWorkloadSecret", fpAdmin, "", "", `{"value":"` + strings.Repeat("v", 5121) + `"}`},
	{"PutKVValue", fpAdmin, "", "key=a", `{}`},
	{"SendQueueMessages", fpAdmin, "", "", `{"messages":[]}`},
	{"SendQueueMessages", fpAdmin, "", "", `{"messages":[{"body":"not base64!!"}]}`},
	{"SendQueueMessages", fpAdmin, "", "", `{"messages":[{"body":"aGk=","delaySeconds":99999}]}`},
	{"PullQueueMessages", fpAdmin, "", "", `{"waitMs":99999}`},
	{"PullQueueMessages", fpAdmin, "", "", `{"batchSize":0}`},
	{"PullQueueMessages", fpAdmin, "", "", `{"batchSize":1,"bogus":1}`},
	{"PullQueueMessages", fpAdmin, "", "", `{"batchSize":1,"bogus":1,"other":2}`},
	{"PullQueueMessages", fpAdmin, "", "", ``},
	{"AckQueueMessages", fpAdmin, "", "", `{"deadLetterQueue":"UPPER"}`},
	{"AckQueueMessages", fpAdmin, "", "", `{"bogus":1}`},
	{"AckQueueMessages", fpAdmin, "", "", ``},
	{"AppendAudit", fpHost, "", "", `{"records":[{"kind":"allow"}]}`},
	{"AppendStoreJournal", fpAdmin, "", "", `{"after":-1,"entries":[]}`},
	// A journal entry that is not kvwire, then a KV read of that store (the
	// read is the 5xx; the pair stays in this order).
	{"AppendStoreJournal", fpAdmin, "{tenant}\nsupport\nkv\npoison", "", `{"after":0,"entries":[{"ckey":"a","data":"aGVsbG8="}]}`},
	{"GetKVValue", fpAdmin, "{tenant}\nsupport\npoison", "key=a", ""},
	{"RepairStore", fpAdmin, "", "", `{"skip":-1}`},
	{"ReportStoreStatus", fpHost, "", "epoch={epoch}", `{"incarnation":"x"}`},
	{"RejournalStoreHost", fpHost, "", "epoch={epoch}", `{"phase":"nope"}`},
	{"RetireStoreJournal", fpHost, "", "epoch={epoch}", `{"after":0}`},
	{"CreateUpgrade", fpAdmin, "", "", `{"to":"1.0.0","settleSeconds":-1}`},
	{"ActOnUpgrade", fpAdmin, "", "", `{"action":"dance"}`},
	{"DecideApproval", fpAdmin, "", "", `{"decision":"maybe"}`},
	{"PutTenantNotifications", fpAdmin, "", "", `{"webhook":{}}`},
	{"PutTenantNotifications", fpAdmin, "", "", `{"webhook":{"url":"http://hooks.t.ts.net/x","bogus":1}}`},
	{"PutTenantTelemetry", fpAdmin, "", "", `{"otlp":{}}`},
	{"QueryD1", fpAdmin, "", "", `{"queries":[]}`},
	{"R2ReferencedBlobs", fpHost, "{tenant}\nsupport\nblobs", "", `{"ids":["not-hex"]}`},
	{"R2ReferencedBlobs", fpHost, "{tenant}\nsupport\nblobs", "", `{"bogus":1}`},
	{"R2ReferencedBlobs", fpHost, "{tenant}\nsupport\nblobs", "", `{"Ids":[]}`},
	{"R2ReferencedBlobs", fpHost, "{tenant}\nsupport\nblobs", "", ``},
	{"CreateContainerReservation", fpHost, "", "", `{"tenantID":"{tenant}","workload":"support","class":"Sandbox","object":"a","epoch":{epoch},"resources":{"vcpu":1}}`},
	{"ImportReleases", fpAdmin, "", "", `{"entries":"x"}`},
	{"UpdateWorkloadPublic", fpAdmin, "", "", `{}`},
	{"UpdateWorkloadPublic", fpAdmin, "", "", `{"exposed":"yes"}`},
	{"CreatePromotion", fpAdmin, "", "", `{}`},
	{"DrainHost", fpAdmin, "", "", `{"dryRun":"yes"}`},
	{"DrainHost", fpAdmin, "", "", `{"dryRun":true,"bogus":1}`},
	{"DrainHost", fpAdmin, "", "", `{"dryRun":true,"bogus":1,"other":2}`},
	{"ReportHostPaths", fpHost, "", "", `{}`},
	{"CreatePublicImage", fpAdmin, "", "", `{"ref":"x","arches":"amd64"}`},
	{"MCPRequest", fpAdmin, "", "", `[]`},
	{"MCPRequest", fpAdmin, "", "", `"x"`},
	{"MCPRequest", fpAdmin, "", "", `{`},
	{"MCPRequest", fpAdmin, "", "", ``},
	{"MCPRequest", fpAdmin, "", "", `{"jsonrpc":"1.0","id":1,"method":"ping"}`},
	{"MCPRequest", fpMCP, "", "", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"kill","arguments":{}}}`},
	{"MCPRequest", fpHost, "", "", `{"jsonrpc":"2.0","id":1,"method":"ping"}`},
	{"MCPRequest", fpUser, "", "", `{"jsonrpc":"2.0","id":1,"method":"ping"}`},
	// callers the gates refuse before any handler
	{"GetStatus", fpUser, "", "", ""},
	{"GetStatus", fpNobody, "", "", ""},
	{"GetStatus", fpHostUnregistered, "", "", ""},
	{"GetStatus", fpMCP, "", "", ""},
	{"GetHealthz", fpHostUnregistered, "", "", ""},
	{"GetTenant", fpHostUnregistered, "", "", ""},
	{"RegisterHost", fpHostUnregistered, "h9", "", `{"capacityNodes":1,"tiers":["process"]}`},
	{"GetHost", fpHost, "h2", "", ""},
	{"CreateTenant", fpTenantAdmin, "", "", `{"tailnet":"x.ts.net","mintMode":"oauth"}`},
	{"GetTenant", fpTenantAdmin, "tn-other", "", ""},
	{"DeleteObject", fpTenantAdmin, "", "reason=x", ""},
}
