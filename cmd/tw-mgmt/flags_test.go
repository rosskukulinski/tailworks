package main

import (
	"testing"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/mgmt"
)

// The device delete must come before the host's tombstone ends, or the
// tombstone stops answering object_killed once the device is gone (#489).
func TestMgmtHelpTiming(t *testing.T) {
	if mgmtHostdKillTombstone != hostd.DefaultKillTombstone.String() {
		t.Errorf("mgmtHostdKillTombstone %s, hostd.DefaultKillTombstone %s", mgmtHostdKillTombstone, hostd.DefaultKillTombstone)
	}
	if mgmt.DefaultDeviceDeleteDelay >= hostd.DefaultKillTombstone {
		t.Errorf("mgmt.DefaultDeviceDeleteDelay %s must stay below hostd.DefaultKillTombstone %s", mgmt.DefaultDeviceDeleteDelay, hostd.DefaultKillTombstone)
	}
}
