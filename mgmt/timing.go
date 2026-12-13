package mgmt

import "time"

// Timing constants that other timing constants depend on.
//
// The platform's timing lives next to the code that uses it: the fence in
// hostd/host.go, the leases in types.go, the heartbeat in
// hostd/timing_defaults.go, replica liveness in replicas.go, the store
// clock in storeclock.go, warm keys in warmkeys.go. Several of those values
// are right only relative to another one: a host must have fenced before
// its lease can be taken, a replica must refresh itself well within its
// liveness TTL. ADR-028 ("Timing relations") lists every such pair, and
// TestTimingRelations (timing_test.go) asserts them, so a constant changed
// alone fails there with the name of the one that must move with it. The
// constants below are the ones that had no name of their own.
const (
	// FenceMargin is the least time between a host's self-fence deadline
	// (hostd.MaxFenceAfter) and its namespace lease (NamespaceLeaseTTL):
	// heartbeat round trip plus clock-rate drift (ADR-028 §4).
	FenceMargin = 5 * time.Second
	// DefaultReapInterval is the reaper period (Config.ReapInterval's zero
	// value, tw-mgmt -reap-interval). Each tick refreshes this replica's
	// registry row, so it must stay well below ReplicaLiveTTL.
	DefaultReapInterval = 10 * time.Second
	// credentialMinLife: an auth key's credential is released to its host
	// only with at least this much life left (mintOne, adoptWarmKey). A
	// warm key is handed out with WarmKeyTakeMargin left, which must be
	// more than this.
	credentialMinLife = 15 * time.Second
)
