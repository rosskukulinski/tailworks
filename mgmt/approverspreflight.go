package mgmt

import (
	"encoding/json"
	"slices"

	"github.com/tailscale/hujson"

	"github.com/rosskukulinski/tailworks/internal/approvecap"
)

// Approvers in the deploy preflight (#712): an app whose Workflows nobody
// may approve deploys fine and then waits forever. Who may approve is the
// organization's call, and "nobody yet" is a valid state, so the preflight
// only reports it (UnapprovedWorkflows); it never makes ok false.

// BundleWorkflows is the bundle's Workflow names (wrangler.jsonc or
// wrangler.json "workflows"); none when it has no wrangler config or can't
// be read (the deploy itself reports that).
func BundleWorkflows(bundle []byte) []string {
	files, err := bundleFiles(bundle, "wrangler.jsonc", "wrangler.json")
	if err != nil {
		return nil
	}
	for _, f := range []string{"wrangler.jsonc", "wrangler.json"} {
		b, ok := files[f]
		if !ok {
			continue
		}
		var w struct {
			Workflows []struct {
				Name string `json:"name"`
			} `json:"workflows"`
		}
		std, err := hujson.Standardize(b)
		if err != nil || json.Unmarshal(std, &w) != nil {
			return nil
		}
		var out []string
		for _, wf := range w.Workflows {
			if wf.Name != "" && !slices.Contains(out, wf.Name) {
				out = append(out, wf.Name)
			}
		}
		return out
	}
	return nil
}

// unapprovedWorkflows is r's Workflows that no approve grant covers: none
// whose dst reaches the workload node's tags (the app's own page) or
// tag:tw-mgmt (tw approve, the admin UI) and whose values allow the
// workload and Workflow.
func unapprovedWorkflows(pol *Policy, r PreflightRequest) []string {
	if pol == nil {
		return nil
	}
	var out []string
	for _, wf := range r.Workflows {
		covered := false
		for _, g := range pol.Grants {
			vals, ok := g.App[approvecap.Cap]
			if !ok {
				continue
			}
			reaches := slices.Contains(g.Dst, "*") || slices.Contains(g.Dst, MgmtTag) ||
				slices.ContainsFunc(r.WorkloadTags, func(t string) bool { return slices.Contains(g.Dst, t) })
			if reaches && approvecap.Covers(vals, r.Workload, wf) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, wf)
		}
	}
	return out
}
