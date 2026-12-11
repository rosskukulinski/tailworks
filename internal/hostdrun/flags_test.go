package hostdrun

import (
	"testing"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// -kill-tombstone's help names mgmt's device delete delay.
func TestFlagsTimingHint(t *testing.T) {
	if flagsMgmtDeviceDeleteDelay != mgmt.DefaultDeviceDeleteDelay.String() {
		t.Errorf("flagsMgmtDeviceDeleteDelay %s, mgmt.DefaultDeviceDeleteDelay %s", flagsMgmtDeviceDeleteDelay, mgmt.DefaultDeviceDeleteDelay)
	}
}
