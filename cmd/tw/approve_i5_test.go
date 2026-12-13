package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rosskukulinski/tailworks/internal/approvecap"
)

// TestRT_I5_ApproveErrorTerminalInjection (#1096, invariant I5): the error
// a decision gets is text the host, or the workload behind it, wrote: a
// message, a cap_missing snippet and missing, and from an older mgmt that
// passed the host's answer on, the code itself. `tw approve` prints every
// part escaped, and --json keeps the exact strings. So is an approval's
// status, which the host answers too, in the list and after a decision.
func TestRT_I5_ApproveErrorTerminalInjection(t *testing.T) {
	// ESC (SGR, OSC title with BEL), C1 CSI, a bidi override, NUL and DEL.
	const hostile = "\x1b[31mRED\x1b]0;pwned\x07\u009b1m\u202eevil\x00\x7f"
	answers := map[string]map[string]any{
		"down": {"code": "upstream_unavailable", "message": "approval delivery: " + hostile},
		"denied": {"code": "cap_missing", "message": "bob may not approve " + hostile,
			"snippet": `{"src": ["bob` + hostile + `"], "dst": ["tag:tw-mgmt"], "app": {"` + approvecap.Cap + `": [{}]}}`,
			"missing": map[string]any{"cap": approvecap.Cap, "step": "s" + hostile}},
		"old-mgmt": {"code": "teapot" + hostile, "message": "m " + hostile},
	}
	decided := map[string]any{"tenantID": "tn_1", "workload": "refunds", "workflow": "refund", "instance": "ok", "step": "s",
		"type": "approval", "status": "approved" + hostile, "requestedAt": "2026-12-13T00:00:00Z"}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/whoami" {
			json.NewEncoder(w).Encode(map[string]any{"kind": "user", "login": "bob@example.com", "actor": "bob@example.com", "mgmt": map[string]any{}})
			return
		}
		if r.Method == "GET" && r.URL.Path == "/v1/tenants/tn_1/approvals" {
			json.NewEncoder(w).Encode(map[string]any{"approvals": []any{decided}})
			return
		}
		inst, ok := strings.CutPrefix(r.URL.Path, "/v1/tenants/tn_1/workloads/refunds/approvals/refund/")
		if r.Method == "POST" && inst == "ok" {
			json.NewEncoder(w).Encode(map[string]any{"approval": decided})
			return
		}
		a := answers[inst]
		if r.Method != "POST" || !ok || a == nil {
			w.WriteHeader(404)
			json.NewEncoder(w).Encode(map[string]any{"code": "not_found", "message": r.URL.Path})
			return
		}
		b := map[string]any{"doc_url": "https://github.com/rosskukulinski/tailworks/blob/master/docs/errors.md#x", "trace_id": "7f3a" + hostile}
		for k, v := range a {
			b[k] = v
		}
		w.WriteHeader(503)
		json.NewEncoder(w).Encode(b)
	}))
	t.Cleanup(api.Close)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "link.json"), []byte(`{"endpoint":"`+api.URL+`","linkedAt":"2026-11-15T00:00:00Z"}`), 0o600)
	t.Cleanup(func() { jsonOut = false })

	// terminalSafe fails when s would reach the terminal with a raw control
	// byte (other than LF and TAB), a C1 control or a bidi control.
	terminalSafe := func(what, s string) {
		t.Helper()
		for i := 0; i < len(s); i++ {
			if c := s[i]; (c < 0x20 && c != '\n' && c != '\t') || c == 0x7f {
				t.Fatalf("%s: raw control byte %#x at %d:\n%q", what, c, i, s)
			}
		}
		if !utf8.ValidString(s) {
			t.Fatalf("%s: invalid UTF-8:\n%q", what, s)
		}
		for _, r := range s {
			if (r >= 0x80 && r <= 0x9f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
				t.Fatalf("%s: rune %U reaches the terminal:\n%q", what, r, s)
			}
		}
	}

	// hostile as termsafe shows it.
	const esc = "\\x1b[31mRED\\x1b]0;pwned\\x07\\u009b1m\\u202eevil\\x00\\x7f"
	for _, c := range []struct {
		inst  string
		shown []string // lines (or parts of them) of the human output
	}{
		{"down", []string{"error [upstream_unavailable]: approval delivery: " + esc, "  trace 7f3a" + esc + " · "}},
		{"denied", []string{"error [cap_missing]: bob may not approve " + esc, "  fix: add to your tailnet policy:\n", `      {"src": ["bob` + esc + `"]`, `  missing: {"cap":`}},
		{"old-mgmt", []string{"error [teapot" + esc + "]: m " + esc + "\n", "/docs/errors.md#teapot" + esc + "\n"}},
	} {
		inst := c.inst
		args := []string{"--state-dir", dir, "--tenant", "tn_1", "--workflow", "refund", "refunds", inst}
		err := cmdApprove(args)
		if err == nil {
			t.Fatalf("%s: tw approve succeeded", inst)
		}
		human := captureStderr(t, func() { printErr(err) })
		terminalSafe(inst, human)
		for _, s := range c.shown { // shown, escaped
			if !strings.Contains(human, s) {
				t.Fatalf("%s: no %q in:\n%s", inst, s, human)
			}
		}

		jsonOut = true
		js := captureStderr(t, func() { printErr(err) })
		jsonOut = false
		for i := 0; i < len(js); i++ {
			if c := js[i]; (c < 0x20 && c != '\n') || c == 0x7f {
				t.Fatalf("%s --json: raw %#x at %d", inst, c, i)
			}
		}
		if strings.ContainsRune(js, '\u202e') || strings.ContainsRune(js, '\u009b') {
			t.Fatalf("%s --json: raw bidi/C1 rune:\n%s", inst, js)
		}
		var v struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(js), &v); err != nil {
			t.Fatalf("%s --json does not parse: %v\n%s", inst, err, js)
		}
		if v.Error.Code != answers[inst]["code"] || v.Error.Message != answers[inst]["message"] {
			t.Fatalf("%s --json: %+v, want the exact code and message", inst, v.Error)
		}
	}

	for _, args := range [][]string{
		{"refunds"}, // the list
		{"--workflow", "refund", "refunds", "ok"}, // a decision that went through
	} {
		what := "tw approve " + strings.Join(args, " ")
		out, err := captureStdout(t, func() error {
			return cmdApprove(append([]string{"--state-dir", dir, "--tenant", "tn_1"}, args...))
		})
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		terminalSafe(what, out)
		if !strings.Contains(out, "approved"+esc) {
			t.Fatalf("%s: no escaped status in:\n%s", what, out)
		}

		js, err := captureStdout(t, func() error {
			return cmdApprove(append([]string{"--state-dir", dir, "--tenant", "tn_1", "--json"}, args...))
		})
		jsonOut = false
		if err != nil {
			t.Fatalf("%s --json: %v", what, err)
		}
		terminalSafe(what+" --json", js)
		var v struct {
			Approvals []struct{ Status string } `json:"approvals"`
			Approval  *struct{ Status string }  `json:"approval"`
		}
		if err := json.Unmarshal([]byte(js), &v); err != nil {
			t.Fatalf("%s --json does not parse: %v\n%s", what, err, js)
		}
		status := ""
		if v.Approval != nil {
			status = v.Approval.Status
		} else if len(v.Approvals) == 1 {
			status = v.Approvals[0].Status
		}
		if status != "approved"+hostile {
			t.Fatalf("%s --json: status %q, want the exact one", what, status)
		}
	}
}
