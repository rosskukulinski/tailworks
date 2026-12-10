package main

// tw uninstall on a host joined with tw up --join (#752): there is no local
// mgmt to wait for, purge with or deregister through. It stops the
// supervisor, removes the login service, the state dir and the install
// prefix as on any other install. Taking the host out of the fleet stays
// mgmt's (tw host rm where mgmt runs), so that is left for you, named.

import (
	"fmt"
	"os"
	"runtime"
)

// uninstallJoinedPlan is planUninstall's tailworks section on a joined host.
func uninstallJoinedPlan(s *state, p *uninstallPlan) {
	r := &p.res
	step := func(f string, a ...any) { r.Steps = append(r.Steps, fmt.Sprintf(f, a...)) }
	manual := func(f string, a ...any) { r.Manual = append(r.Manual, fmt.Sprintf(f, a...)) }
	step("no purge: this is host %s, joined to mgmt %s (tw up --join); its objects are mgmt's", s.Cfg.HostID, s.Cfg.JoinMgmtURL)
	if p.running {
		step("stop tailworks (tw down)")
	}
	if serviceIsFor(s) {
		step("remove the login service %s", serviceUnitPath())
	}
	manual("take host %s out of the fleet where mgmt runs (%s), or from a linked machine: tw host drain %s && tw host rm %s",
		s.Cfg.HostID, s.Cfg.JoinMgmtURL, s.Cfg.HostID, s.Cfg.HostID)
	if runtime.GOOS == "linux" {
		manual("loginctl disable-linger %s   (if you turned lingering on for tw up's service and nothing else needs it)", nonEmpty(os.Getenv("USER"), "$USER"))
	}
}

// uninstallJoinedWhat is the confirmation's line on a joined host.
func uninstallJoinedWhat(s *state, keep bool) string {
	if keep {
		return "tw uninstall stops host " + s.Cfg.HostID + " and removes the install (the state dir is kept)"
	}
	return "tw uninstall stops host " + s.Cfg.HostID + " and deletes " + s.Dir + ": the host agent's state and its node login"
}
