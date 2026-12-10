package approvecap

import "github.com/rosskukulinski/tailworks/internal/policy"

// The grants tailworks suggests when someone may not decide yet (a
// cap_missing snippet, tw deploy's warning, tw policy's approvers section).
// docs/approvals.md shows the same two shapes.

// MgmtTag is mgmt's tag (mgmt.MgmtTag; mgmt imports this package): tw
// approve and the admin UI decide through mgmt, so their grant's dst is it.
const MgmtTag = "tag:tw-mgmt"

// Scope narrows a suggested grant's value to these workloads and Workflows
// (nil: not narrowed).
type Scope struct {
	Workloads []string
	Workflows []string
}

func (s Scope) app() map[string]any {
	v := map[string]any{}
	if len(s.Workloads) > 0 {
		v["workloads"] = s.Workloads
	}
	if len(s.Workflows) > 0 {
		v["workflows"] = s.Workflows
	}
	return map[string]any{Cap: []map[string]any{v}}
}

// NodeGrant is the grant that lets src decide the approvals in s on the
// app's own page (/_tw/approvals): dst the node's tags, ip the ports it
// serves (tcp:80, and tcp:443 with tailnet.https).
func NodeGrant(src string, nodeTags []string, https bool, s Scope) map[string]any {
	ip := []string{"tcp:80"}
	if https {
		ip = append(ip, "tcp:443")
	}
	return map[string]any{"src": []string{src}, "dst": nodeTags, "ip": ip, "app": s.app()}
}

// MgmtGrant is the grant that lets src decide the approvals in s with tw
// approve and the admin UI: dst tag:tw-mgmt.
func MgmtGrant(src string, s Scope) map[string]any {
	return map[string]any{"src": []string{src}, "dst": []string{MgmtTag}, "ip": []string{"tcp:443", "tcp:80"}, "app": s.app()}
}

// Snippet renders grants as the API's snippet field does (one line,
// policy.Snippet.Inline): "grants": [ {…}, {…} ].
func Snippet(grants ...map[string]any) string {
	return policy.Snippet{Grants: grants}.Inline()
}
