package approvecap

import "encoding/json"

// Covers reports whether some grant lets its holder decide at least some
// approvals of workload's Workflow workflow: its workloads and workflows
// allow them. Steps, decisions and limits may still narrow it; this is the
// deploy's "can anyone approve at all" check (#712), not an authorisation.
func Covers(grants []json.RawMessage, workload, workflow string) bool {
	for _, raw := range grants {
		var g Grant
		if json.Unmarshal(raw, &g) == nil && listOK(g.Workloads, workload) && listOK(g.Workflows, workflow) {
			return true
		}
	}
	return false
}
