package main

import (
	"fmt"
	"os"

	"github.com/rosskukulinski/tailworks/hostd"
)

// The fence warning (issue #909). While tw upgrade restarts mgmt, hosts
// added with `tw host add` can't heartbeat. A host with no successful
// heartbeat for hostd.DefaultFenceAfter stops every workload whose
// deployment says fence (Durable Objects or Workflows in a class not
// marked "fence": "never", ADR-028 §3) and redeploys it when mgmt answers
// again; stateless workloads keep serving. So tw upgrade counts those
// workloads before it stops anything and says so in one line
// (docs/upgrading.md, "What stops while mgmt restarts"): in the plan, and
// on stderr right before the stop.

// fenced reports whether the fence would stop this deployment: its
// workload is stateful, and its host runs it or is about to.
func (d upgradeDeployment) fenced() bool {
	if !d.Fence {
		return false
	}
	switch d.Status {
	case "stopped", "superseded", "failed":
		return false
	}
	return true
}

// fenceWarning is the one-line warning for the snapshot's stateful
// workloads, or "" when none would pause.
func fenceWarning(snap deploymentsSnapshot) string {
	n := 0
	for _, d := range snap {
		if d.fenced() {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	verb := "pause"
	if n == 1 {
		verb = "pauses"
	}
	return fmt.Sprintf("%s %s if mgmt is down longer than %d s (fence); see docs/upgrading.md",
		plural(n, "stateful workload"), verb, int(hostd.DefaultFenceAfter.Seconds()))
}

// preUpgradeWarnings are the plan's warnings about the deployments: the
// ones that aren't active (notActiveWarnings), then the fence warning.
func preUpgradeWarnings(snap deploymentsSnapshot) []string {
	out := notActiveWarnings(snap)
	if w := fenceWarning(snap); w != "" {
		out = append(out, w)
	}
	return out
}

// warnFence prints the fence warning on stderr, one line, right before the
// upgrade stops tailworks. Not in --json mode, whose stderr carries only
// the error line: the result's plan.warnings has it.
func warnFence(jsonMode bool, snap deploymentsSnapshot) {
	if jsonMode {
		return
	}
	if w := fenceWarning(snap); w != "" {
		fmt.Fprintln(os.Stderr, "warning: "+w)
	}
}
