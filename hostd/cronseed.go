package hostd

import "time"

// cronSeed starts w's cron memory from the minute mgmt hands over in the
// assignment (Assignment.cronLast, Unix ms): the last minute any host
// reported for the workload. Without it, the host a workload moved to
// knew only what it ran itself, so a clock behind the old host's (or
// stepped back after the move) reran minutes the old host had run (#600).
// The heartbeat reports w.cronLast back (statusSnapshot).
//
// It only moves w.cronLast forward, and ignores a minute more than
// cronLastAhead ahead of this host's clock (the old host's clock was
// fast), as the on-disk store does. Caller holds w.mu.
func (h *Host) cronSeed(w *workload, ms int64) {
	if ms <= 0 {
		return
	}
	now := h.now()
	key := w.tenantID + "/" + w.name
	if w.cronLast.IsZero() {
		w.cronLast = h.cronLasts.load(key, now) // cronlast.go: what this host ran before a restart (#594)
	}
	t := time.UnixMilli(ms).UTC()
	if !t.After(w.cronLast) {
		return
	}
	if t.After(now.Add(cronLastAhead)) {
		h.log.Warn("cron: mgmt's last minute for the workload is far ahead of this host's clock (the old host's was fast?); not holding triggers back for it",
			"workload", key, "lastMinute", t, "now", now.UTC())
		return
	}
	w.cronLast = t
	h.cronLasts.save(key, t)
}
