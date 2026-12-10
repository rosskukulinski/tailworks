package main

import (
	"fmt"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// serviceDefaultNote follows tw deploy's "✓ service" line for a Service the
// workload got by default (replicas > 1, no tailnet.service;
// mgmt/servicedefault.go), "" otherwise.
func serviceDefaultNote(hasService bool, cfg *mgmt.TwConfig) string {
	if !hasService || !cfg.ServiceDefaulted() {
		return ""
	}
	return "             (default for replicas > 1; `tailnet.service: false` turns it off)\n"
}

func printServiceDefault(hasService bool, cfg *mgmt.TwConfig) {
	fmt.Print(serviceDefaultNote(hasService, cfg))
}

// serviceDefaultPreflightFix adds the opt-out to a failed preflight whose
// only Service problem is a defaulted Service the policy doesn't
// auto-approve: setting tailnet.service false deploys the replicas without
// one.
func serviceDefaultPreflightFix(cfg *mgmt.TwConfig, pf mgmt.PreflightResult, e *cliErr) *cliErr {
	if pf.ServiceUnapproved && cfg.ServiceDefaulted() {
		e.Fix = append(e.Fix, mgmt.ServiceDefaultOptOut)
	}
	return e
}
