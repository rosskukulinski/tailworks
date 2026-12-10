package mgmt

import (
	"slices"
	"testing"
)

// The preflight reports Workflows nobody may approve (#712): a grant of
// cap/approve to the workload's tags or to tag:tw-mgmt, with values that
// allow the workload and Workflow, covers one.
func TestUnapprovedWorkflows(t *testing.T) {
	t.Parallel()
	const capKey = `"github.com/rosskukulinski/tailworks/cap/approve"`
	req := PreflightRequest{Workload: "refunds", WorkloadTags: []string{"tag:tw-wl-refunds"}, Workflows: []string{"refund"}}
	for _, tc := range []struct {
		name   string
		grants string
		want   []string
	}{
		{"no approve grant", `{"src": ["autogroup:member"], "dst": ["tag:tw-wl-refunds"], "ip": ["tcp:80"]}`, []string{"refund"}},
		{"to the workload's tag", `{"src": ["group:finance"], "dst": ["tag:tw-wl-refunds"], "ip": ["tcp:80"], "app": {` + capKey + `: [{"workflows": ["refund"]}]}}`, nil},
		{"to tag:tw-mgmt", `{"src": ["group:finance"], "dst": ["tag:tw-mgmt"], "ip": ["tcp:443"], "app": {` + capKey + `: [{"workloads": ["refunds"]}]}}`, nil},
		{"to another app's tag", `{"src": ["group:finance"], "dst": ["tag:tw-wl-other"], "ip": ["tcp:80"], "app": {` + capKey + `: [{}]}}`, []string{"refund"}},
		{"for another Workflow", `{"src": ["group:finance"], "dst": ["tag:tw-mgmt"], "app": {` + capKey + `: [{"workflows": ["payout"]}]}}`, []string{"refund"}},
		{"for another workload", `{"src": ["group:finance"], "dst": ["tag:tw-mgmt"], "app": {` + capKey + `: [{"workloads": ["other"]}]}}`, []string{"refund"}},
	} {
		pol, err := ParsePolicy([]byte(`{"grants": [` + tc.grants + `]}`))
		if err != nil {
			t.Fatal(err)
		}
		if got := unapprovedWorkflows(pol, req); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
		noWF := req
		noWF.Workflows = nil
		if got := unapprovedWorkflows(pol, noWF); got != nil {
			t.Errorf("%s, no Workflows: %v", tc.name, got)
		}
	}
}

func TestBundleWorkflows(t *testing.T) {
	t.Parallel()
	b := makeBundle(t, map[string]string{"wrangler.jsonc": `{
		// two Workflows
		"workflows": [{"name": "refund", "binding": "R", "class_name": "R"}, {"name": "payout", "binding": "P", "class_name": "P"}],
	}`})
	if got := BundleWorkflows(b); !slices.Equal(got, []string{"refund", "payout"}) {
		t.Errorf("workflows %v", got)
	}
	if got := BundleWorkflows(makeBundle(t, map[string]string{"wrangler.jsonc": `{"name": "x"}`})); got != nil {
		t.Errorf("none: %v", got)
	}
}
