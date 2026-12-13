package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// remoteReaper is mgmt's reaper for `tw status` on a linked machine (GET
// /v1/status reaper), or nil when mgmt didn't answer.
func remoteReaper(ctx context.Context, s *state) *mgmt.ReaperStatus {
	var st struct {
		Reaper mgmt.ReaperStatus `json:"reaper"`
	}
	if s.mgmt().Do(ctx, "GET", "/v1/status", nil, &st) != nil {
		return nil
	}
	return &st.Reaper
}

// printReaperHalted is `tw status`'s line per reap reason mgmt's reaper has
// halted (issue #902): the reason applies to more live objects than one
// pass may kill, so nothing is killed for it until an operator acts.
func printReaperHalted(st *mgmt.ReaperStatus) {
	if st == nil {
		return
	}
	for _, h := range st.Halted {
		fmt.Printf("✗ reaper      halted: %s applies to %d live objects, more than the %d one pass may kill for one reason, so none of them is killed (oldest: %s)\n",
			tsafe(h.Reason), h.Candidates, st.MaxKills, tsafe(strings.Join(h.Objects, ", ")))
		fmt.Printf("    fix: %s\n", mgmt.ReapHaltFix)
	}
}
