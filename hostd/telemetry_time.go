package hostd

// Bounds on the timestamps tenant code reports to the host API, and emit's
// fallback for a record that still cannot be encoded (issue #1036).

import "time"

// tenantTimeWindow bounds the timestamps a workload's isolate reports on
// the host API (a tail event's time, its log lines' and exceptions' t, a
// runtime span's start and end): a value more than this far from the
// host's clock, either way, is not taken. The isolate runs on this host,
// so a real timestamp is within seconds of the clock. The window also keeps
// every time in a record well inside what encoding/json can write (a
// time.Time marshals only for years 0 through 9999), so a hostile or buggy
// tenant cannot make a record that emit fails to encode.
const tenantTimeWindow = 24 * time.Hour

// tenantTime converts ms, a tenant-supplied Unix time in milliseconds, to
// a time within tenantTimeWindow of now. For anything else (missing or
// zero, far past or future, NaN, beyond int64) it returns fallback: the
// host's time for a record, the record's time for its log lines and
// exceptions, the zero time for a span, whose caller then skips it.
func tenantTime(ms float64, now, fallback time.Time) time.Time {
	lo := float64(now.Add(-tenantTimeWindow).UnixMilli())
	hi := float64(now.Add(tenantTimeWindow).UnixMilli())
	if !(ms >= lo && ms <= hi) { // false for NaN too
		return fallback
	}
	return time.UnixMilli(int64(ms))
}

// encodeFailed is emit's path for a record json.Marshal refused: the loss
// is counted in tw.logs.dropped and said once per process in the host's
// log, never silent. Not reachable from a tenant: tenantTime bounds every
// timestamp a tail event carries, and hostd's own records use its clock.
func (t *telemetry) encodeFailed(w *workload, err error) {
	t.logsDropped.Add(1, w.tenantID, w.name)
	t.encodeOnce.Do(func() {
		t.h.log.Error("request record not encodable; dropped and counted in tw.logs.dropped", "tenant", w.tenantID, "workload", w.name, "err", err)
	})
}
