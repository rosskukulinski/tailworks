package main

// errJoinedCustody is tw custody's refusal on a host joined with tw up
// --join (#1098): custody (the sealing key and the secrets it seals) is
// mgmt's, and mgmt keeps it on the mgmt machine, so there is none here to
// migrate or rotate. It comes before anything is opened: tw custody
// migrate used to open, so create, a store and a custody key in
// <state>/mgmt. cmd is the command to run on the mgmt machine instead.
func errJoinedCustody(s *state, cmd string) error {
	return fail("joined_host", s.Dir+" is a host joined to mgmt "+s.Cfg.JoinMgmtURL+" (tw up --join): there is no custody here; mgmt keeps it on the mgmt machine").
		withFix("run it on the mgmt machine: " + cmd)
}
