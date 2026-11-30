package hostd

import (
	"log/slog"
	"testing"
	"time"
)

// TestCronSeedAfterMove (#600, found by the e2e/dataplane cron loop): the
// host a workload moved to starts from the last minute the old host ran
// (handed over in the assignment), so a clock behind the old host's, or
// stepped back after the move, doesn't rerun it.
func TestCronSeedAfterMove(t *testing.T) {
	// The old host ran 00:05 and reported it.
	old, ow := cronHost("* * * * *")
	if n := names(old.cronDue(at("2027-01-04 00:05:10"))); n != "w:* * * * *@00:05" {
		t.Fatalf("old host: %q", n)
	}
	reported := ow.statusSnapshot().CronLast
	if want := at("2027-01-04 00:05:00").UnixMilli(); reported != want {
		t.Fatalf("heartbeat cronLast = %d, want %d", reported, want)
	}

	// The new host's clock is a minute and a half behind.
	h, w := cronHost("* * * * *")
	h.cronLasts = openCronLast(t.TempDir(), slog.New(slog.DiscardHandler))
	clock := at("2027-01-04 00:03:40")
	h.nowFn = func() time.Time { return clock }
	w.mu.Lock()
	h.cronSeed(w, reported)
	w.mu.Unlock()
	for _, now := range []string{"2027-01-04 00:04:10", "2027-01-04 00:05:10"} {
		if rs := h.cronDue(at(now)); len(rs) != 0 {
			t.Fatalf("new host at %s: reran %s", now, names(rs))
		}
	}
	if n := names(h.cronDue(at("2027-01-04 00:06:10"))); n != "w:* * * * *@00:06" {
		t.Fatalf("the next new minute: %q", n)
	}
	// It is kept on disk too, and a later (stale) assignment doesn't move it back.
	w.mu.Lock()
	h.cronSeed(w, reported)
	got := w.cronLast
	w.mu.Unlock()
	if !got.Equal(at("2027-01-04 00:06:00")) {
		t.Fatalf("cronLast went back to %s", got)
	}
	if d := h.cronLasts.load("tn/w", at("2027-01-04 00:06:10")); !d.Equal(at("2027-01-04 00:06:00")) {
		t.Fatalf("on disk: %s", d)
	}
}

// TestCronSeedFarAheadIgnored: a handed-over minute far ahead of this
// host's clock (the old host's clock was fast) doesn't hold triggers back,
// and one that is behind what this host ran itself doesn't lower it.
func TestCronSeedFarAheadIgnored(t *testing.T) {
	h, w := cronHost("* * * * *")
	clock := at("2027-01-04 00:05:10")
	h.nowFn = func() time.Time { return clock }
	w.mu.Lock()
	h.cronSeed(w, at("2027-01-04 03:00:00").UnixMilli())
	w.mu.Unlock()
	if n := names(h.cronDue(clock)); n != "w:* * * * *@00:05" {
		t.Fatalf("a minute 3 h ahead held the trigger: %q", n)
	}
	w.mu.Lock()
	h.cronSeed(w, at("2027-01-04 00:01:00").UnixMilli())
	got := w.cronLast
	w.mu.Unlock()
	if !got.Equal(at("2027-01-04 00:05:00")) {
		t.Fatalf("an older handed-over minute moved cronLast to %s", got)
	}
}
