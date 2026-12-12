package mgmt

import (
	"slices"
	"testing"

	"github.com/rosskukulinski/tailworks/mgmt/ui"
)

// TestUILiveStatuses: the admin UI lists the objects tw ls lists by default
// (#839), from its own copy of LiveStatuses (it can't import mgmt).
func TestUILiveStatuses(t *testing.T) {
	if !slices.Equal(ui.LiveStatuses, LiveStatuses) {
		t.Fatalf("ui.LiveStatuses %v, mgmt.LiveStatuses %v", ui.LiveStatuses, LiveStatuses)
	}
}
