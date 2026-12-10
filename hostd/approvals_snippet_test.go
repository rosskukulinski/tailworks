package hostd

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/approvecap"
)

// approvalSnippetGrant is one grant of a cap_missing snippet ("grants": [ … ]).
type approvalSnippetGrant struct {
	Src []string                     `json:"src"`
	Dst []string                     `json:"dst"`
	IP  []string                     `json:"ip"`
	App map[string][]json.RawMessage `json:"app"`
}

func parseApprovalSnippet(t *testing.T, s string) []approvalSnippetGrant {
	t.Helper()
	var p struct {
		Grants []approvalSnippetGrant `json:"grants"`
	}
	if err := json.Unmarshal([]byte("{"+s+"}"), &p); err != nil || len(p.Grants) == 0 {
		t.Fatalf("snippet %q: %v", s, err)
	}
	return p.Grants
}

// A caller with no approve grant who opens the app's page gets the grant
// to add (#713): to this node's own tags and ports, from the caller, and
// a policy with it lets them decide what is waiting.
func TestApprovalsListSnippet(t *testing.T) {
	t.Parallel()
	h, inst := approvalsHost(t, t.TempDir())
	report(t, h, inst, "requested", "wf1", 50)
	wl := inst.w
	pending := h.ListApprovals("tn_a", true)[0]
	node := &object{Tags: []string{"tag:tw-wl-refunds"}}
	get := func(caller map[string]any) (int, map[string]any) {
		w := httptest.NewRecorder()
		h.serveApprovals(w, httptest.NewRequest("GET", "/_tw/approvals", nil), wl, node, map[string]any{"tailscale": map[string]any{"caller": caller}})
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	for _, tc := range []struct {
		name   string
		caller map[string]any
		https  bool
		src    string
		ip     []string
	}{
		{"user", map[string]any{"nodeId": "nBOB", "node": "bob.ts.net.", "user": "bob@example.com", "tags": []string{}}, false, "bob@example.com", []string{"tcp:80"}},
		{"tagged", map[string]any{"nodeId": "nBOT", "node": "bot.ts.net.", "tags": []string{"tag:oncall-bot"}}, false, "tag:oncall-bot", []string{"tcp:80"}},
		{"https", map[string]any{"nodeId": "nBOB", "node": "bob.ts.net.", "user": "bob@example.com", "tags": []string{}}, true, "bob@example.com", []string{"tcp:80", "tcp:443"}},
	} {
		wl.httpsOn.Store(tc.https)
		c, r := get(tc.caller)
		if c != 403 || r["code"] != "cap_missing" {
			t.Fatalf("%s: %d %v", tc.name, c, r)
		}
		s, _ := r["snippet"].(string)
		gs := parseApprovalSnippet(t, s)
		g := gs[0]
		if len(gs) != 1 || !slices.Equal(g.Src, []string{tc.src}) || !slices.Equal(g.Dst, []string{"tag:tw-wl-refunds"}) || !slices.Equal(g.IP, tc.ip) {
			t.Errorf("%s: snippet %s", tc.name, s)
		}
		if ok, why := approvecap.Check(g.App[ApproveCap], pending.target(), "approve"); !ok {
			t.Errorf("%s: a policy with %s still can't approve: %v", tc.name, s, why)
		}
	}
}

// A refused decision's snippet names the real dst: the node's tags on the
// node, tag:tw-mgmt (its own grant) through mgmt; either one, added, lets
// the decision through.
func TestApprovalDecisionSnippet(t *testing.T) {
	t.Parallel()
	a := &Approval{Workload: "refunds", Workflow: "refund", Step: "wait-for-approval", Facts: map[string]float64{"amount": 70}}
	node := approvalNode{tags: []string{"tag:tw-wl-refunds", "tag:tw-extra"}}
	for _, tc := range []struct {
		via string
		dst []string
	}{
		{"tailnet", []string{"tag:tw-wl-refunds", "tag:tw-extra"}},
		{"mgmt", []string{"tag:tw-mgmt"}},
	} {
		e := authorizeApproval(nil, a, "approve", Approver{User: "bob@example.com", Via: tc.via}, node)
		s := e.Extra["snippet"].(string)
		gs := parseApprovalSnippet(t, s)
		if len(gs) != 1 || !slices.Equal(gs[0].Dst, tc.dst) || strings.Contains(s, "<") {
			t.Errorf("%s: snippet %s", tc.via, s)
		}
		if ok, _ := approvecap.Check(gs[0].App[ApproveCap], a.target(), "approve"); !ok {
			t.Errorf("%s: snippet %s doesn't allow the decision", tc.via, s)
		}
	}
}
