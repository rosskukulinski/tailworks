package main

import "github.com/rosskukulinski/tailworks/mgmt"

// tw upgrade fleet --downgrade (issue #886): a fleet rollback. An upgrade
// run skips hosts that run a release newer than its target, and tw-hostd
// refuses an order for an older release unless mgmt marks it as a
// downgrade; the mark is set only for a run started with this flag. mgmt
// itself is never downgraded by a run (the target may not be older than
// tw-mgmt), so a fleet goes back in two steps: tw upgrade rollback on
// mgmt's machine, then tw upgrade fleet <that version> --downgrade.

// downgradeFlag registers --downgrade on f (upgradeFleetFlags).
func downgradeFlag(f *flags) *bool {
	return f.Bool("downgrade", false, "also install <version> on hosts that run a newer release (a fleet rollback; without it they are skipped, and a host refuses an older release)")
}

// fleetRunKind names the run for prompts and messages.
func fleetRunKind(downgrade bool) string {
	if downgrade {
		return "downgrade"
	}
	return "upgrade"
}

// fleetPlanTitle is printFleetPlan's first line.
func fleetPlanTitle(p mgmt.UpgradePlan) string {
	if p.Downgrade {
		return "Downgrade to tailworks " + p.To + " (hosts that run a newer release install it)"
	}
	return "Upgrade to tailworks " + p.To
}
