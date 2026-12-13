package hostd

import "time"

// The host's kill and heartbeat timing (#489). tw-hostd's flags, the
// embedded host of `tw up` and Config's zero values all use these, so a
// `tw host add` host runs the values `tw up` is tested with.
const (
	// DefaultHeartbeat is the heartbeat and assignment poll period.
	// mgmt.HostLeaseTTL must hold at least three of them (mgmt's
	// TestTimingRelations), so a lost heartbeat or two doesn't make the
	// host dead to placement.
	DefaultHeartbeat = time.Second
	// DefaultKillTombstone keeps a killed node up, answering new
	// connections with object_killed, this long. mgmt deletes the device
	// mgmt.DefaultDeviceDeleteDelay after the kill; keep that below this
	// (mgmt's TestTimingRelations), or the tombstone stops answering once
	// the device is gone.
	DefaultKillTombstone = 12 * time.Second
)
