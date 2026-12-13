package mgmt

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/rosskukulinski/tailworks/internal/approvecap"
	v1 "github.com/rosskukulinski/tailworks/mgmt/api/v1"
)

// hostAnswer is what a fake host answers to a decision: status, content
// type and body.
type hostAnswer struct {
	status int
	ctype  string
	body   string
}

// decideHost registers host id with a push API whose POST
// /v1/approvals/decide answers answers[instance].
func decideHost(t *testing.T, e *testEnv, id string, answers map[string]hostAnswer) {
	t.Helper()
	sock := filepath.Join(filepath.Dir(filepath.Dir(e.sock)), id+".sock") // the env's own short temp dir
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var d struct {
			Instance string `json:"instance"`
		}
		json.NewDecoder(r.Body).Decode(&d)
		a, ok := answers[d.Instance]
		if r.Method != "POST" || r.URL.Path != "/v1/approvals/decide" || !ok {
			t.Errorf("fake host: unexpected %s %s for instance %q", r.Method, r.URL.Path, d.Instance)
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", a.ctype)
		w.WriteHeader(a.status)
		io.WriteString(w, a.body)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	if _, _, err := e.m.RegisterHost(context.Background(), RegisterRequest{HostID: id, CapacityNodes: 100, Tiers: []string{"process"}, PushURL: "unix://" + sock}, "", ""); err != nil {
		t.Fatal(err)
	}
}

// TestDecideApprovalHostCodes (#1096): DecideApproval passes on only the
// codes hostd's decision path answers, each at mgmt's status for it, and
// turns any other answer of the host (a code outside that list, a code
// that isn't a code, no code) into 502 host_unavailable whose message
// names the host's status and code, never the host's text. Every response
// is checked against the spec, so none answers a code outside ErrorCode.
func TestDecideApprovalHostCodes(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	tn := v1Tenant(t, e, "a.ts.net", nil)
	js := "application/json"
	answers := map[string]hostAnswer{
		// Outside the list: the workload's own code, a catalog code hostd's
		// decision path never answers, one that isn't code-shaped, none.
		"teapot":     {418, js, `{"code":"teapot_error","message":"\u001b[2Jwritten by the workload"}`},
		"catalog":    {502, js, `{"code":"bootstrap_failed","message":"from the host"}`},
		"not-a-code": {403, js, `{"code":"\u001b]0;pwned\u0007` + strings.Repeat("x", 200) + `","message":"m"}`},
		"no-code":    {500, "text/plain", "boom"},
		// The list, each at mgmt's status whatever the host's was.
		"down":      {503, js, `{"code":"upstream_unavailable","message":"workload refunds has no running instance"}`},
		"several":   {400, js, `{"code":"bad_request","message":"the instance waits for several approvals; name the step"}`},
		"denied":    {403, js, `{"code":"cap_missing","message":"no grant","snippet":"{}","missing":{"cap":"` + approvecap.Cap + `"}}`},
		"no-id":     {401, js, `{"code":"no_identity","message":"an approval needs a verified tailnet identity"}`},
		"elsewhere": {404, js, `{"code":"unknown_object","message":"workload refunds does not run here"}`},
		"decided":   {418, js, `{"code":"approval_not_pending","message":"refund/decided step \"s\" is approved"}`},
	}
	decideHost(t, e, "h1", answers)
	if _, err := e.store.AcquireLease(context.Background(), LeaseName(tn, "refunds"), "h1", time.Minute, time.Now()); err != nil {
		t.Fatal(err)
	}
	val, err := v1.NewValidator()
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{M: e.m}
	whois := func(context.Context, string) (WhoIsInfo, error) {
		return WhoIsInfo{NodeID: "nBOB", Name: "bob-laptop.a.ts.net.", Login: "bob@example.com", Caps: []string{approvecap.Cap},
			CapValues: map[string][]json.RawMessage{approvecap.Cap: {json.RawMessage(`{"workflows":["refund"]}`)}}}, nil
	}
	h := srv.TailnetHandler(whois, val.Middleware(specReporter(t))(srv.Handler())) // every response checked against the spec
	decide := func(instance string) (int, http.Header, map[string]any) {
		t.Helper()
		r := httptest.NewRequest("POST", "/v1/tenants/"+tn+"/workloads/refunds/approvals/refund/"+instance, strings.NewReader(`{"decision":"approve"}`))
		r.RemoteAddr = "100.64.0.5:1"
		r.Header.Set("Content-Type", js)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: body %q: %v", instance, w.Body.String(), err)
		}
		return w.Code, w.Header(), out
	}

	for _, c := range []struct {
		instance string
		status   int
		code     string
		message  string // exact, when set
	}{
		{"teapot", 502, "host_unavailable", "host h1 answered 418 teapot_error"},
		{"catalog", 502, "host_unavailable", "host h1 answered 502 bootstrap_failed"},
		{"not-a-code", 502, "host_unavailable", ""},
		{"no-code", 502, "host_unavailable", "host h1 answered 500 Internal Server Error"},
		{"down", 503, "upstream_unavailable", "workload refunds has no running instance"},
		{"several", 400, "bad_request", "the instance waits for several approvals; name the step"},
		{"denied", 403, "cap_missing", "no grant"},
		{"no-id", 403, "no_identity", "an approval needs a verified tailnet identity"},
		{"elsewhere", 404, "not_found", "workload refunds does not run here"},
		{"decided", 409, "approval_not_pending", `refund/decided step "s" is approved`},
	} {
		st, hdr, b := decide(c.instance)
		msg, _ := b["message"].(string)
		if st != c.status || b["code"] != c.code || hdr.Get("Tw-Error") != c.code || c.message != "" && msg != c.message {
			t.Errorf("%s: got %d %s (Tw-Error %q) %q, want %d %s %q", c.instance, st, b["code"], hdr.Get("Tw-Error"), msg, c.status, c.code, c.message)
		}
		if c.code == "cap_missing" && (b["snippet"] != "{}" || b["missing"] == nil) {
			t.Errorf("%s: the snippet and missing are not passed on: %v", c.instance, b)
		}
		if c.code != "cap_missing" && (b["snippet"] != nil || b["missing"] != nil) {
			t.Errorf("%s: only cap_missing carries the host's snippet and missing: %v", c.instance, b)
		}
	}
	// A code that isn't one is named printable and clipped.
	_, _, b := decide("not-a-code")
	msg, _ := b["message"].(string)
	if !strings.HasPrefix(msg, "host h1 answered 403 ?]0;pwned?xxx") || !strings.HasSuffix(msg, "…") || len(msg) > 100 ||
		strings.IndexFunc(msg, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		t.Errorf("not-a-code: message %q", msg)
	}

	// The check has teeth: what mgmt answered before (the host's own code,
	// at the host's status) breaks the spec.
	r := httptest.NewRequest("POST", "/v1/tenants/"+tn+"/workloads/refunds/approvals/refund/teapot", strings.NewReader(`{"decision":"approve"}`))
	r.Header.Set("Content-Type", js)
	route, err := val.ValidateRequest(r)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(map[string]any{"code": "teapot_error", "message": "written by the workload",
		"doc_url": "https://github.com/rosskukulinski/tailworks/blob/master/docs/errors.md#teapot_error", "trace_id": "7f3a"})
	if err := val.ValidateResponse(r, route, nil, 418, http.Header{"Content-Type": {js}, "Tw-Error": {"teapot_error"}}, before); err == nil {
		t.Error("the spec accepts an error code outside ErrorCode: this test can't see #1096")
	}
	if err := val.ValidateResponse(r, route, nil, 503, http.Header{"Content-Type": {js}, "Tw-Error": {"upstream_unavailable"}},
		bytes.Replace(before, []byte("teapot_error"), []byte("upstream_unavailable"), -1)); err != nil {
		t.Errorf("503 upstream_unavailable: %v", err)
	}
}
