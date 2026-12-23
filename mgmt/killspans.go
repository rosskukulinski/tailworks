package mgmt

import "time"

// defaultKillPushTimeout is Config.KillPushTimeout's default. hostd answers
// POST /v1/push/kill only after workerd confirms the in-process kill (#94);
// on a loaded host that took 2.7–7.5 s where it usually takes 60 ms, so
// PushTimeout's 2 s left Pushed empty for a kill that did land (#1067).
const defaultKillPushTimeout = 5 * time.Second

// pushKill is the tier-1 kill push, bounded by KillPushTimeout.
func (m *Mgmt) pushKill(hostID, objectID, reason string) error {
	return m.pushWithin(hostID, "/v1/push/kill", map[string]any{"objectID": objectID, "reason": reason}, m.cfg.KillPushTimeout)
}

// killSpans times one Kill, stage by stage, for the "kill spans" log line
// (like "mint spans"), so a slow kill shows where the time went (#1067):
//
//   - load: the requested object and, with cascade, its descendants;
//   - store: the kill writes, leases and revocations (pre-push);
//   - push: the tier-1 pushes to the lease holders, in parallel;
//   - post: custody, key revoke, device delete and audit (post-push).
//
// Durations use the replica's monotonic clock: diagnostics only.
type killSpans struct {
	start, last             time.Time
	load, store, push, post time.Duration
}

func newKillSpans() killSpans {
	now := time.Now()
	return killSpans{start: now, last: now}
}

// mark sets *d to the time since the previous mark.
func (s *killSpans) mark(d *time.Duration) {
	now := time.Now()
	*d = now.Sub(s.last)
	s.last = now
}

func (s *killSpans) attrs() []any {
	return []any{"load_ms", msf(s.load), "store_ms", msf(s.store), "push_ms", msf(s.push), "post_ms", msf(s.post),
		"total_ms", msf(s.last.Sub(s.start))}
}

func (m *Mgmt) logKillSpans(id string, res KillResult, sp killSpans) {
	m.log.Info("kill spans", append([]any{"object", id, "killed", len(res.Killed), "pushed", len(res.Pushed), "errors", len(res.Errors)}, sp.attrs()...)...)
}
