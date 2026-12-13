package hostd

import "sync"

// When a tick lists the assignments (issue #898). Every heartbeat used to
// be followed by GET /v1/hosts/{id}/assignments, whatever had changed:
// with N hosts that was N listings a second on mgmt, each a join and
// several reads per deployment. mgmt's heartbeat reply now carries
// assignmentsVersion, which changes exactly when the host's assignments
// do (a deployment joins or leaves them, a lease changes epoch), so a
// tick lists only when:
//
//   - the version differs from the one the last successful listing was
//     answered with (hostd just started, or something changed);
//   - mgmt reports no version (older than #898; every tick, as before);
//   - a push (TriggerSync), a revoke or a failed heartbeat asked for it;
//   - AssignmentsRefreshTicks heartbeats have passed since the last
//     listing: a mgmt change the version doesn't cover (a tenant's
//     settings) still reaches the host, within 10 s at the default
//     heartbeat. Deploys, undeploys, moves and `tw expose` are pushed,
//     so the refresh is a safety net, not their delivery path.

// AssignmentsRefreshTicks is how many heartbeats a host lets pass before
// it lists its assignments although their version is unchanged.
const AssignmentsRefreshTicks = 10

// assignSync is the decision; Host.tick consults it after each heartbeat.
type assignSync struct {
	mu      sync.Mutex
	version string // the last heartbeat reply's assignmentsVersion
	listed  string // the version at the last successful listing
	force   bool   // list at the next tick, whatever the version
	since   int    // heartbeats since the last listing
}

// heartbeat records a heartbeat reply: its version, and whether mgmt
// asked for a listing (assignmentsChanged).
func (a *assignSync) heartbeat(version string, changed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.version = version
	a.force = a.force || changed
	a.since++
}

// needed reports whether this tick lists the assignments.
func (a *assignSync) needed() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.force || a.version == "" || a.version != a.listed || a.since >= AssignmentsRefreshTicks
}

// synced records a successful listing, at the last heartbeat's version.
// (If the assignments changed between that heartbeat and the listing, the
// next heartbeat's version differs and the host lists once more: a
// change is never missed, at most listed twice.)
func (a *assignSync) synced() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.listed, a.force, a.since = a.version, false, 0
}

// invalidate makes the next tick list: a push, a revoke, a failed
// heartbeat (the host may have fenced; its redeploys come from the
// listing).
func (a *assignSync) invalidate() {
	a.mu.Lock()
	a.force = true
	a.mu.Unlock()
}
