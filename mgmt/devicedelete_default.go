package mgmt

import "time"

// DefaultDeviceDeleteDelay is tw-mgmt's and `tw up`'s device delete delay
// (kill tier 2; #489): the host's tombstone answers new connections with
// object_killed until the device goes. Keep it below
// hostd.DefaultKillTombstone (TestTimingRelations). Config's zero value
// still deletes the device inline with the kill.
const DefaultDeviceDeleteDelay = 8 * time.Second
