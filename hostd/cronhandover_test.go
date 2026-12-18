package hostd

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestCronHandoverOnMove (#1130, found by the nightly e2e-dataplane-cron,
// seed 20261215): a planned move a moment after the old host ran a minute,
// before its next heartbeat could report it, doesn't run that minute again
// on the new host. The old host answers mgmt's handover with the minute and
// runs no later one; the new host starts from it.
func TestCronHandoverOnMove(t *testing.T) {
	old, ow := cronHost("* * * * *")
	ow.epoch, ow.deploymentID = 2, "dp_old"
	mux := http.NewServeMux()
	old.pushHandlers(mux)
	handover := func(body string) (int, cronHandoverResponse) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/push/cron-handover", strings.NewReader(body)))
		var res cronHandoverResponse
		if rec.Code == 200 {
			if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
				t.Fatal(err)
			}
		}
		return rec.Code, res
	}

	// 08:45:00.07: the old host runs 08:45. Its next heartbeat would be at
	// 08:45:02 or later; the move comes first.
	ran := old.cronDue(at("2026-12-15 08:45:00").Add(70 * time.Millisecond))
	if n := names(ran); n != "w:* * * * *@08:45" {
		t.Fatalf("old host: %q", n)
	}
	finishCronRuns(ran)

	// A body without an epoch (not mgmt's handover) is refused and holds nothing.
	if code, _ := handover(`{"tenantID":"tn","workload":"w"}`); code != 400 {
		t.Fatalf("no epoch: %d", code)
	}
	// mgmt's handover at epoch 2, just before it moves the lease to epoch 3.
	code, res := handover(`{"tenantID":"tn","workload":"w","epoch":2}`)
	if code != 200 || res.DeploymentID != "dp_old" || res.CronLast != at("2026-12-15 08:45:00").UnixMilli() {
		t.Fatalf("handover: %d %+v", code, res)
	}
	// The old host, not synced yet, runs no later minute.
	if rs := old.cronDue(at("2026-12-15 08:46:00").Add(50 * time.Millisecond)); len(rs) != 0 {
		t.Fatalf("old host ran %s after handing over", names(rs))
	}

	// The new host gets the minute in its assignment (mgmt stores it in
	// workload_cron_last) and its scheduler fires at 08:45:02.
	h, w := cronHost("* * * * *")
	h.cronLasts = openCronLast(t.TempDir(), slog.New(slog.DiscardHandler))
	h.nowFn = func() time.Time { return at("2026-12-15 08:45:02") }
	w.mu.Lock()
	h.cronSeed(w, res.CronLast)
	w.mu.Unlock()
	if rs := h.cronDue(at("2026-12-15 08:45:02").Add(347 * time.Millisecond)); len(rs) != 0 {
		t.Fatalf("new host reran %s", names(rs))
	}
	if n := names(h.cronDue(at("2026-12-15 08:46:00").Add(50 * time.Millisecond))); n != "w:* * * * *@08:46" {
		t.Fatalf("new host, next minute: %q", n)
	}
	// The heartbeat still reports it, for a later move (#600).
	if got := w.statusSnapshot().CronLast; got != at("2026-12-15 08:46:00").UnixMilli() {
		t.Fatalf("new host's heartbeat cronLast = %d", got)
	}

	// The workload comes back to the old host at a later epoch: the hold
	// is for epoch 2 only.
	ow.mu.Lock()
	ow.epoch = 4
	ow.mu.Unlock()
	if n := names(old.cronDue(at("2026-12-15 08:47:00").Add(50 * time.Millisecond))); n != "w:* * * * *@08:47" {
		t.Fatalf("back at epoch 4: %q", n)
	}
}

// TestCronHandoverReleased: a move that failed after the handover gives
// the triggers back (mgmt's release), and a hold mgmt never released ends
// by itself.
func TestCronHandoverReleased(t *testing.T) {
	h, w := cronHost("* * * * *")
	w.epoch = 5
	h.cronHandover(cronHandoverRequest{TenantID: "tn", Workload: "w", Epoch: 5})
	if rs := h.cronDue(at("2027-01-04 00:05:10")); len(rs) != 0 {
		t.Fatalf("held: ran %s", names(rs))
	}
	h.cronHandover(cronHandoverRequest{TenantID: "tn", Workload: "w", Epoch: 4, Release: true}) // not this hold
	if rs := h.cronDue(at("2027-01-04 00:06:10")); len(rs) != 0 {
		t.Fatalf("released another epoch's hold: ran %s", names(rs))
	}
	h.cronHandover(cronHandoverRequest{TenantID: "tn", Workload: "w", Epoch: 5, Release: true})
	rs := h.cronDue(at("2027-01-04 00:07:10"))
	if n := names(rs); n != "w:* * * * *@00:07" {
		t.Fatalf("released: %q", n)
	}
	finishCronRuns(rs)

	// Not released: the hold lasts at most cronHandoverHold.
	h.cronHandover(cronHandoverRequest{TenantID: "tn", Workload: "w", Epoch: 5})
	if d := time.Until(w.cronHoldUntil); d <= 0 || d > h.cronHandoverHold() {
		t.Fatalf("hold for %v", d)
	}
	w.mu.Lock()
	w.cronHoldUntil = time.Now().Add(-time.Millisecond)
	w.mu.Unlock()
	if n := names(h.cronDue(at("2027-01-04 00:08:10"))); n != "w:* * * * *@00:08" {
		t.Fatalf("expired hold: %q", n)
	}
	// A workload that isn't here answers no minute.
	if res := h.cronHandover(cronHandoverRequest{TenantID: "tn", Workload: "other", Epoch: 1}); res != (cronHandoverResponse{}) {
		t.Fatalf("unknown workload: %+v", res)
	}
}
