package main

import (
	"testing"

	"github.com/rosskukulinski/tailworks/hostd"
)

// -device-delete-delay's help spells out hostd's tombstone, since tw-mgmt
// doesn't link hostd (#489). The delay's relation to the tombstone is
// asserted with the other timing relations in mgmt's TestTimingRelations.
func TestMgmtHelpTiming(t *testing.T) {
	if mgmtHostdKillTombstone != hostd.DefaultKillTombstone.String() {
		t.Errorf("mgmtHostdKillTombstone %s, hostd.DefaultKillTombstone %s", mgmtHostdKillTombstone, hostd.DefaultKillTombstone)
	}
}
