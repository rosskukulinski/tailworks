package main

import (
	"strings"

	"github.com/rosskukulinski/tailworks/internal/auditfmt"
)

// auditKindsFlag is tw audit --kind: kinds, comma-separated or repeated.
type auditKindsFlag []string

func (k *auditKindsFlag) String() string { return strings.Join(*k, ",") }

func (k *auditKindsFlag) Set(v string) error {
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			*k = append(*k, s)
		}
	}
	return nil
}

// auditHidePlumbing: tw audit's text output leaves out the plumbing kinds
// (auditfmt.Plumbing) unless --all or --kind asks for records, or --json
// wants them all (#406).
func auditHidePlumbing(json, all bool, kinds []string) bool {
	return !json && !all && len(kinds) == 0
}

// auditHiddenLine is the footer naming what was hidden and how to see it.
func auditHiddenLine(counts map[string]int) string {
	s := auditfmt.HiddenSummary(counts)
	if s == "" {
		return ""
	}
	return s + "; --all or --kind <kind> shows them"
}
