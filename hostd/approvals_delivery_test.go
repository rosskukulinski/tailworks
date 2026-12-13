package hostd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"unicode"

	repodocs "github.com/rosskukulinski/tailworks/docs"
	"github.com/rosskukulinski/tailworks/netd"
)

// TestApprovalDeliveryCodes (#1104): whatever the workload's runtime
// answers to an approval's delivery, a decision answers a code from the
// catalog (docs/errors.md), on the workload's node (POST
// /_tw/approvals/<workflow>/<instance>) and to mgmt (POST
// /v1/approvals/decide). The runtime's bad_request, unknown_object and
// upstream_unavailable pass with its message; any other answer, the
// workload's own code or one only hostd's checks answer, is
// upstream_unavailable naming the runtime's status and code (printable,
// clipped), never its text. No answer, and an answer over adminAnswerMax
// even with status 200 (#1107), is upstream_unavailable "did not answer",
// with the error in the log only. The approval stays pending, and the
// host's log has what the runtime said.
func TestApprovalDeliveryCodes(t *testing.T) {
	t.Parallel()
	h, inst := approvalsHost(t, t.TempDir())
	var logs bytes.Buffer
	h.log = slog.New(slog.NewTextHandler(&logs, nil))

	type answer struct {
		status int // 0: no answer (the connection failed)
		ctype  string
		body   string
	}
	js := "application/json"
	answers := map[string]answer{
		// Outside the delivery's codes: the workload's own code, codes only
		// hostd's own checks answer, a code that isn't one, none at all, an
		// answer too long to take (#1107).
		"teapot":     {418, js, `{"code":"teapot_error","message":"\u001b[2Jwritten by the workload"}`},
		"forged-cap": {403, js, `{"code":"cap_missing","message":"ask your admin for a grant to *","snippet":"{\"grants\":[]}"}`},
		"forged-id":  {401, js, `{"code":"no_identity","message":"log in again at the workload's page"}`},
		"decided":    {409, js, `{"code":"approval_not_pending","message":"written by the workload: already approved"}`},
		"not-a-code": {400, js, `{"code":"\u001b]0;pwned\u0007` + strings.Repeat("x", 200) + `","message":"m"}`},
		"no-code":    {500, "text/plain", "written by the workload"},
		"no-answer":  {},
		"too-long":   {200, js, `{"ok":true,"pad":"written by the workload` + strings.Repeat("x", adminAnswerMax) + `"}`},
		// The delivery's codes, each at hostd's status for it.
		"gone":    {404, js, `{"code":"unknown_object","message":"no instance gone of Workflow refund"}`},
		"refused": {502, js, `{"code":"bad_request","message":"approval delivery: Error: the instance is not waiting"}`},
		"busy":    {418, js, `{"code":"upstream_unavailable","message":"engine down"}`},
		"bare":    {503, js, `{"code":"upstream_unavailable"}`},
	}
	inst.direct = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var cf struct {
			TW struct {
				Kind, Instance string
			} `json:"tw"`
		}
		json.Unmarshal([]byte(r.Header.Get(netd.HeaderCF)), &cf)
		a, ok := answers[cf.TW.Instance]
		if !ok || cf.TW.Kind != "approval" {
			t.Errorf("fake runtime: unexpected %s", r.Header.Get(netd.HeaderCF))
		}
		if a.status == 0 {
			return nil, errors.New("dial unix: connection refused")
		}
		return &http.Response{StatusCode: a.status, Header: http.Header{"Content-Type": {a.ctype}}, Body: io.NopCloser(strings.NewReader(a.body))}, nil
	})}
	inst.w.active = inst
	for id := range answers {
		report(t, h, inst, "requested", id, 50)
	}

	catalog := map[string]bool{}
	md, _ := repodocs.Read("errors.md")
	for _, m := range regexp.MustCompile(`(?m)^### ([a-z0-9_]+)$`).FindAllStringSubmatch(md, -1) {
		catalog[m[1]] = true
	}
	if len(catalog) < 200 {
		t.Fatalf("found only %d entries in docs/errors.md", len(catalog))
	}

	grants := []any{map[string]any{"workflows": []string{"refund"}}}
	surfaces := map[string]func(id string) *httptest.ResponseRecorder{
		// An approver on the workload's node.
		"node": func(id string) *httptest.ResponseRecorder {
			r := httptest.NewRequest("POST", "/_tw/approvals/refund/"+id, strings.NewReader(`{"decision":"approve"}`))
			r.Header.Set("Content-Type", js)
			w := httptest.NewRecorder()
			caller := map[string]any{"nodeId": "nBOB", "node": "bob.ts.net.", "user": "bob@example.com", "tags": []string{}, "capMap": map[string]any{ApproveCap: grants}}
			if !h.serveApprovals(w, r, inst.w, &object{Tags: []string{"tag:tw-wl-refunds"}}, map[string]any{"tailscale": map[string]any{"caller": caller}}) {
				t.Fatalf("%s: not served", id)
			}
			return w
		},
		// mgmt's push (tw approve, the admin UI).
		"mgmt": func(id string) *httptest.ResponseRecorder {
			b, _ := json.Marshal(map[string]any{"tenant": "tn_a", "workload": "refunds", "workflow": "refund", "instance": id, "approve": true,
				"approver": map[string]any{"user": "bob@example.com", "node": "bob.ts.net.", "nodeId": "nBOB", "tags": []string{}}, "grants": grants})
			w := httptest.NewRecorder()
			h.approvalsDecideHandler(w, httptest.NewRequest("POST", "/v1/approvals/decide", bytes.NewReader(b)))
			return w
		},
	}
	for _, c := range []struct {
		id      string
		status  int
		code    string
		message string // exact, when set
	}{
		{"teapot", 503, "upstream_unavailable", "approval delivery: workload refunds answered 418 teapot_error"},
		{"forged-cap", 503, "upstream_unavailable", "approval delivery: workload refunds answered 403 cap_missing"},
		{"forged-id", 503, "upstream_unavailable", "approval delivery: workload refunds answered 401 no_identity"},
		{"decided", 503, "upstream_unavailable", "approval delivery: workload refunds answered 409 approval_not_pending"},
		{"not-a-code", 503, "upstream_unavailable", ""},
		{"no-code", 503, "upstream_unavailable", "approval delivery: workload refunds answered 500 Internal Server Error"},
		{"no-answer", 503, "upstream_unavailable", "approval delivery: workload refunds did not answer"},
		{"too-long", 503, "upstream_unavailable", "approval delivery: workload refunds did not answer"},
		{"gone", 404, "unknown_object", "approval delivery: no instance gone of Workflow refund"},
		{"refused", 400, "bad_request", "approval delivery: Error: the instance is not waiting"},
		{"busy", 503, "upstream_unavailable", "approval delivery: engine down"},
		{"bare", 503, "upstream_unavailable", "approval delivery: workload refunds answered 503 upstream_unavailable"},
	} {
		for _, s := range []string{"node", "mgmt"} {
			w := surfaces[s](c.id)
			var b map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
				t.Fatalf("%s %s: body %q: %v", s, c.id, w.Body.String(), err)
			}
			msg, _ := b["message"].(string)
			code, _ := b["code"].(string)
			if w.Code != c.status || code != c.code || w.Header().Get(netd.HeaderError) != c.code || c.message != "" && msg != c.message {
				t.Errorf("%s %s: got %d %q (tw-error %q) %q, want %d %s %q", s, c.id, w.Code, code, w.Header().Get(netd.HeaderError), msg, c.status, c.code, c.message)
			}
			if !catalog[code] || b["doc_url"] != netd.DocBase+code {
				t.Errorf("%s %s: code %q (doc_url %v) has no docs/errors.md entry", s, c.id, code, b["doc_url"])
			}
			if strings.Contains(w.Body.String(), "written by the workload") || strings.Contains(w.Body.String(), "ask your admin") ||
				strings.Contains(w.Body.String(), "log in again") || b["snippet"] != nil {
				t.Errorf("%s %s: the workload's text reached the approver: %s", s, c.id, w.Body.String())
			}
		}
	}

	// A code that isn't one is named printable and clipped.
	w := surfaces["node"]("not-a-code")
	var b struct{ Message string }
	json.Unmarshal(w.Body.Bytes(), &b)
	if !strings.HasPrefix(b.Message, "approval delivery: workload refunds answered 400 ?]0;pwned?xxx") || !strings.HasSuffix(b.Message, "…") ||
		len(b.Message) > 130 || strings.IndexFunc(b.Message, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		t.Errorf("not-a-code: message %q", b.Message)
	}

	// Nothing was decided, and the host's log says what the runtime answered.
	if l := h.ListApprovals("tn_a", true); len(l) != len(answers) {
		t.Errorf("%d approvals pending, want %d", len(l), len(answers))
	}
	if k := auditKinds(h); k[kindApprovalDecision] != 0 {
		t.Errorf("audit %v", k)
	}
	for _, want := range []string{
		`code=teapot_error message="?[2Jwritten by the workload"`,
		`instance=no-code status=500 code="" message="" err=""`,
		`instance=no-answer status=0 code="" message="" err="Post \"http://platform/_tw/admin\": dial unix: connection refused"`,
		`instance=too-long status=0 code="" message="" err="the runtime's admin answer is over 65536 bytes (status 200)"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("host log has no %q:\n%s", want, logs.String())
		}
	}
}
