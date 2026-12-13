package main

import (
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// TestPrintReaperHalted: tw status says nothing about a reaper that is
// fine (or unknown), and one line plus the fix per halted reason.
func TestPrintReaperHalted(t *testing.T) {
	if out := printed(t, func() { printReaperHalted(nil) }); out != "" {
		t.Errorf("unknown reaper: %q", out)
	}
	if out := printed(t, func() { printReaperHalted(&mgmt.ReaperStatus{OK: true, Holder: true, MaxKills: 100}) }); out != "" {
		t.Errorf("healthy reaper: %q", out)
	}
	halted := &mgmt.ReaperStatus{MaxKills: 100, Halted: []mgmt.ReapHalt{{Reason: "ttl_expired", Candidates: 1000, Objects: []string{"obj_a", "obj_b"}}}}
	out := printed(t, func() { printReaperHalted(halted) })
	for _, want := range []string{"✗ reaper", "ttl_expired applies to 1000 live objects", "more than the 100 one pass may kill", "oldest: obj_a, obj_b", "fix: ", "-reap-max-kills"} {
		if !strings.Contains(out, want) {
			t.Errorf("tw status lacks %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "\n") != 2 {
		t.Errorf("want one line and its fix:\n%s", out)
	}
}
