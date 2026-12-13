package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rosskukulinski/tailworks/internal/approvecap"
	"github.com/rosskukulinski/tailworks/internal/policy"
	"github.com/rosskukulinski/tailworks/mgmt"
)

// Approvers (#712). An app whose Workflows wait for approvals needs
// someone with a github.com/rosskukulinski/tailworks/cap/approve grant, or
// its approvals wait forever. Who may approve is the organization's call
// and "nobody yet" is a valid state, so tw deploy only warns (the preflight
// reports unapprovedWorkflows) and tw policy only suggests the grants; the
// src is left for the operator, and --apply never writes them.

// approverSrc is the src tw leaves for the operator to fill in.
const approverSrc = "<who approves>"

// appWorkflows is the app's Workflow names (wrangler "workflows").
func appWorkflows(a *app) []string {
	ws, _ := a.Wrangler["workflows"].([]any)
	var out []string
	for _, w := range ws {
		m, _ := w.(map[string]any)
		if n, _ := m["name"].(string); n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// approverWorkloadTags is the workload node's tags (the default when
// tailworks.jsonc names none).
func approverWorkloadTags(a *app) []string {
	if a.Cfg != nil && len(a.Cfg.Tailnet.Tags) > 0 {
		return a.Cfg.Tailnet.Tags
	}
	return []string{"tag:tw-wl-" + workloadLabel(a.Name)}
}

func approverHTTPS(a *app) bool { return a.Cfg != nil && a.Cfg.Tailnet.HTTPS }

// approverWarning is tw deploy's warning when the preflight found the
// app's Workflows that no approve grant covers, and the grant to paste:
// "" when the policy wasn't read (policyRead false), the app has no
// Workflows, or every one is covered.
func approverWarning(a *app, pf mgmt.PreflightResult, policyRead bool) (warning, grant string) {
	if !policyRead {
		return "", ""
	}
	var wfs []string
	for _, w := range appWorkflows(a) {
		if slices.Contains(pf.UnapprovedWorkflows, w) {
			wfs = append(wfs, w)
		}
	}
	if len(wfs) == 0 {
		return "", ""
	}
	warning = fmt.Sprintf("%s has Workflows but no one can approve them yet: add a %s grant (docs/approvals.md)", a.Name, approvecap.Cap)
	grant = policy.EntryHuJSON(approvecap.NodeGrant(approverSrc, approverWorkloadTags(a), approverHTTPS(a), approvecap.Scope{Workflows: wfs}))
	return warning, grant
}

// noteApprovers prints approverWarning (unless --json) and adds it to the
// deploy result's warnings.
func noteApprovers(a *app, pf mgmt.PreflightResult, policyRead, asJSON bool, res *deployResult) {
	w, g := approverWarning(a, pf, policyRead)
	if w == "" {
		return
	}
	res.Warnings = append(slices.Clip(res.Warnings), w+": "+g)
	if !asJSON {
		fmt.Printf("! %s\n  %s\n", w, g)
	}
}

// approverGrants is tw policy's optional approvers section for an app
// with Workflows ("" without): the two grants of docs/approvals.md, to the
// workload's tags (the app's page) and to tag:tw-mgmt (tw approve, the
// admin UI), with the app's real tags and Workflows.
func approverGrants(a *app) string {
	wfs := appWorkflows(a)
	if len(wfs) == 0 {
		return ""
	}
	s := policy.Snippet{Grants: []map[string]any{
		approvecap.NodeGrant(approverSrc, approverWorkloadTags(a), approverHTTPS(a), approvecap.Scope{Workflows: wfs}),
		approvecap.MgmtGrant(approverSrc, approvecap.Scope{Workloads: []string{a.Name}, Workflows: wfs}),
	}}
	return s.Paste([]string{"approve on the app's page (/_tw/approvals)", "tw approve and the admin UI"})
}

// printApproverGrants prints approverGrants after tw policy's required
// lines, with whether someone may approve yet (when the policy was read).
func printApproverGrants(a *app, res policyResult) {
	if res.ApproverGrants == "" {
		return
	}
	fmt.Println()
	if w, _ := approverWarning(a, res.Preflight, res.Checked); w != "" {
		fmt.Printf("! approvers  no one can approve %s yet\n", tsafe(strings.Join(res.Preflight.UnapprovedWorkflows, ", ")))
	}
	fmt.Printf("Optional: who may approve %s's Workflows. tailworks can't know who should, so tw policy --apply never writes these; fill in src:\n\n", a.Name)
	for _, l := range strings.Split(res.ApproverGrants, "\n") {
		fmt.Printf("  %s\n", l)
	}
}
