package main

import (
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/mgmt"
)

func approversApp(workflows ...string) *app {
	a := &app{Name: "refunds", Cfg: &mgmt.TwConfig{}, Wrangler: map[string]any{}}
	a.Cfg.Tailnet.Tags = []string{"tag:tw-wl-refunds"}
	if len(workflows) > 0 {
		var ws []any
		for _, w := range workflows {
			ws = append(ws, map[string]any{"name": w, "binding": "B", "class_name": "C"})
		}
		a.Wrangler["workflows"] = ws
	}
	return a
}

// tw deploy warns when the preflight found Workflows no approve grant
// covers, and only then (#712).
func TestApproverWarning(t *testing.T) {
	t.Parallel()
	unapproved := mgmt.PreflightResult{OK: true, UnapprovedWorkflows: []string{"refund"}}
	for _, tc := range []struct {
		name       string
		a          *app
		pf         mgmt.PreflightResult
		policyRead bool
		warns      bool
	}{
		{"Workflows, no approve grant", approversApp("refund"), unapproved, true, true},
		{"Workflows, a matching grant (to either dst)", approversApp("refund"), mgmt.PreflightResult{OK: true}, true, false},
		{"no Workflows", approversApp(), unapproved, true, false},
		{"policy unreadable", approversApp("refund"), mgmt.PreflightResult{OK: true}, false, false},
		{"policy unreadable, whatever the result says", approversApp("refund"), unapproved, false, false},
	} {
		w, g := approverWarning(tc.a, tc.pf, tc.policyRead)
		if (w != "") != tc.warns {
			t.Errorf("%s: warning %q", tc.name, w)
		}
		if !tc.warns {
			continue
		}
		want := `{ "src": ["<who approves>"], "dst": ["tag:tw-wl-refunds"], "ip": ["tcp:80"], "app": {"github.com/rosskukulinski/tailworks/cap/approve":[{"workflows":["refund"]}]} }`
		if !strings.HasPrefix(w, "refunds has Workflows but no one can approve them yet") || g != want {
			t.Errorf("%s:\n%s\n%s", tc.name, w, g)
		}
		var res deployResult
		noteApprovers(tc.a, tc.pf, tc.policyRead, true, &res)
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], want) {
			t.Errorf("%s: --json warnings %q", tc.name, res.Warnings)
		}
	}
}

// tw policy's approvers section: both grants, with the app's tags and
// Workflows, src left to fill in; none without Workflows.
func TestApproverGrants(t *testing.T) {
	t.Parallel()
	if s := approverGrants(approversApp()); s != "" {
		t.Errorf("no Workflows: %q", s)
	}
	s := approverGrants(approversApp("refund"))
	for _, want := range []string{
		`{ "src": ["<who approves>"], "dst": ["tag:tw-wl-refunds"], "ip": ["tcp:80"], "app": {"github.com/rosskukulinski/tailworks/cap/approve":[{"workflows":["refund"]}]} }`,
		`{ "src": ["<who approves>"], "dst": ["tag:tw-mgmt"], "ip": ["tcp:443", "tcp:80"], "app": {"github.com/rosskukulinski/tailworks/cap/approve":[{"workflows":["refund"],"workloads":["refunds"]}]} }`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("approvers section lacks %s:\n%s", want, s)
		}
	}
}
