package main

import (
	"os"
	"path/filepath"
	"syscall"

	"github.com/rosskukulinski/tailworks/internal/npminstall"
)

// Fleet upgrades on a joined host (#751). The supervisor of a host joined
// with tw up --join passes -self-upgrade to its host agent when tw-hostd
// runs from an install.sh prefix, as the old hand-run `tw-hostd
// -self-upgrade` under systemd did: an upgrade run in mgmt pushes the
// release, the host agent verifies it, runs its install.sh into the prefix
// (tw, tw-mgmt and tw-hostd alike) and exits with status 75. The
// supervisor then re-executes itself from the prefix's new tw, which
// starts the new tw-hostd: same pid, so the pid file, the login service
// and `tw status` see one supervisor throughout.
//
// An npm install doesn't self-upgrade: npm owns those binaries (tw-hostd
// -self-upgrade refuses to start there). The supervisor leaves the flag
// out, the host registers without the self-upgrade feature, and an upgrade
// run shows it as an operator step and waits for it to re-register at the
// target. tw status and tw doctor on the host say which applies. So does a
// binary that isn't in an install.sh prefix (a dev build).

// hostdExitRestart is tw-hostd's exit status after a self-upgrade
// installed a release (cmd/tw-hostd ExitRestart).
const hostdExitRestart = 75

// joinUpgrade is how a joined host takes a fleet upgrade run.
type joinUpgrade struct {
	Self   bool   // the host agent runs with -self-upgrade
	Prefix string // the install.sh prefix it upgrades (Self)
	Why    string // why not (!Self)
}

// joinUpgradeOf is joinUpgrade for the tw-hostd binary hostdBin.
func joinUpgradeOf(hostdBin string) joinUpgrade {
	if p := prefixOfBinary(hostdBin); p != "" { // upgrade_prefix.go: not npm
		return joinUpgrade{Self: true, Prefix: p}
	}
	if in, npm := npminstall.Of(hostdBin); npm {
		return joinUpgrade{Why: "an npm install (" + in.Package + "): npm owns the binaries, so the host agent doesn't install releases itself"}
	}
	return joinUpgrade{Why: "tw-hostd doesn't run from an install.sh prefix (" + filepath.Dir(hostdBin) + "), so it doesn't install releases itself"}
}

// joinedHostdArgs is -self-upgrade for a joined host that can take one.
func joinedHostdArgs(c Config, hostdBin string) []string {
	if !c.joined() || !joinUpgradeOf(hostdBin).Self {
		return nil
	}
	return []string{"-self-upgrade"}
}

// joinedOnHostdExit is the supervisor's hook for the host agent's exit on
// a joined host that self-upgrades (nil otherwise): status 75 re-executes
// the supervisor from the upgraded prefix (not once it is stopping). It
// runs before the supervisor restarts tw-hostd. If the exec fails, the supervisor
// carries on and restarts tw-hostd, which is the new one either way.
func joinedOnHostdExit(c Config, hostdBin string, logf func(string, ...any), stopping <-chan struct{}) func(code int) {
	ju := joinUpgradeOf(hostdBin)
	if !c.joined() || !ju.Self {
		return nil
	}
	return func(code int) {
		select {
		case <-stopping:
			return // tw down raced the restart: stop as asked
		default:
		}
		if code != hostdExitRestart {
			return
		}
		tw := filepath.Join(ju.Prefix, "bin", "tw")
		logf("tw-hostd installed an upgrade (exit %d): restarting the supervisor from %s", code, tw)
		err := syscall.Exec(tw, append([]string{tw}, os.Args[1:]...), os.Environ())
		logf("restart from %s: %v; restarting tw-hostd only", tw, err)
	}
}

// joinUpgradeLine is tw status's and tw doctor's word on fleet upgrades
// on a joined host.
func joinUpgradeLine(ju joinUpgrade) string {
	if ju.Self {
		return "fleet upgrade runs install releases here (tw-hostd -self-upgrade into " + ju.Prefix + ")"
	}
	return "fleet upgrade runs don't install releases here: " + ju.Why + "; a run shows this host as an operator step until it re-registers at the target (upgrade it here: " + installChannel().upgradeCommand("") + ")"
}

// joinUpgradeHere is joinUpgrade for this machine's tw-hostd.
func joinUpgradeHere() joinUpgrade {
	bin, err := findBin("tw-hostd")
	if err != nil {
		return joinUpgrade{Why: err.Error()}
	}
	return joinUpgradeOf(bin)
}
