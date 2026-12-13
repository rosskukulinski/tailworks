package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// TestUpgradeFleetDowngradeFlag (#886): --downgrade sets the request's
// downgrade field and nothing else does; it is a fleet-only flag, and it
// doesn't hide the subcommand from upgradeSubcommand.
func TestUpgradeFleetDowngradeFlag(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{[]string{"0.7.0"}, false},
		{[]string{"0.7.0", "--downgrade"}, true},
		{[]string{"--downgrade", "0.7.0"}, true},
		{[]string{"-downgrade", "0.7.0", "--soak", "0s"}, true},
	} {
		f := newFlags("upgrade fleet")
		o := upgradeFleetFlags(f, nil, nil)
		pos, err := f.parse(c.args)
		if err != nil {
			t.Fatalf("%v: %v", c.args, err)
		}
		want, err := upgradeWantVersion(pos, "tw upgrade fleet")
		if err != nil {
			t.Fatalf("%v: %v", c.args, err)
		}
		req := o.request(want)
		if req.To != "0.7.0" || req.Downgrade != c.want {
			t.Errorf("%v: request %+v, want to 0.7.0 downgrade=%v", c.args, req, c.want)
		}
		if set := setFlags(f, o.names); slices.Contains(set, "--downgrade") != c.want {
			t.Errorf("%v: fleet-only flags set %v", c.args, set)
		}
	}
	if sub, rest := upgradeSubcommand([]string{"--downgrade", "fleet", "0.7.0"}, "fleet"); sub != "fleet" || strings.Join(rest, " ") != "--downgrade 0.7.0" {
		t.Errorf("upgradeSubcommand with --downgrade first: %q %v", sub, rest)
	}
	if !strings.Contains(upgradeUsage, "[--downgrade]") {
		t.Error("tw upgrade's usage doesn't name --downgrade")
	}
	if got := fleetPlanTitle(mgmt.UpgradePlan{To: "0.7.0", Downgrade: true}); !strings.HasPrefix(got, "Downgrade to tailworks 0.7.0") {
		t.Errorf("downgrade plan title %q", got)
	}
	if got := fleetPlanTitle(mgmt.UpgradePlan{To: "0.7.0"}); got != "Upgrade to tailworks 0.7.0" {
		t.Errorf("plan title %q", got)
	}
	if fleetRunKind(true) != "downgrade" || fleetRunKind(false) != "upgrade" {
		t.Error("fleetRunKind")
	}
}
