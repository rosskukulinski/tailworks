package hostd

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/internal/obs"
)

// A tail event's time, and its log lines' and exceptions' t, are the
// tenant's only within tenantTimeWindow of the host's clock (issue #1036).
// A far-future time (the fuzzer's seed, year 33658, which time.Time refuses
// to marshal) or a far-past one is replaced by the host's time, or the
// record's for a log line or exception, so the record is written with its
// other fields intact; an in-window time is kept.
func TestTailBoundsTenantTime(t *testing.T) {
	t.Parallel()
	h, w := telHost(t, TelemetryOptions{RecordRate: 1e6, RecordBurst: 1e6})
	inst := w.active
	now := time.Now()
	inWindow := now.Add(-time.Second).UnixMilli()
	var ev tailEvent
	if err := json.Unmarshal([]byte(`{"time":1000000000000000,"outcome":"ok","event":"fetch","method":"GET","path":"/x","status":200,`+
		`"logs":[{"t":1000000000000000,"level":"log","msg":"far future"},{"t":`+strconv.FormatInt(inWindow, 10)+`,"level":"warn","msg":"in window"},`+
		`{"t":-1e300,"level":"log","msg":"far past"},{"level":"log","msg":"no time"}],`+
		`"exceptions":[{"t":1e19,"name":"TypeError","message":"boom"}]}`), &ev); err != nil {
		t.Fatal(err)
	}
	h.tel.tail(inst, nil, &ev)
	// The seed itself (testdata/fuzz/FuzzTailBody/time-year-out-of-range):
	// the time with a traceparent, so the record waits for an ingress half.
	var seed tailEvent
	if err := json.Unmarshal([]byte(`{"time":1000000000000000,"trACepArent":"00-00000000000000000000000000000001-0000000000000001-00"}`), &seed); err != nil {
		t.Fatal(err)
	}
	h.tel.tail(inst, nil, &seed)
	h.tel.flushPending(time.Time{})

	recs := records(t, h.RequestLogPath("tnA", "web"))
	if len(recs) != 2 {
		t.Fatalf("%d records written, want 2: %+v", len(recs), recs)
	}
	within := func(what string, tm time.Time) {
		t.Helper()
		if d := tm.Sub(now); d < -time.Second || d > time.Minute {
			t.Fatalf("%s time %v is %v from the host's clock", what, tm, d)
		}
	}
	rec := recs[0]
	within("record", rec.Time)
	if rec.Outcome != "ok" || rec.Event != "fetch" || rec.Method != "GET" || rec.Path != "/x" || rec.Status != 200 {
		t.Fatalf("record lost fields: %+v", rec)
	}
	if len(rec.Logs) != 4 || len(rec.Exceptions) != 1 {
		t.Fatalf("record has %d logs and %d exceptions, want 4 and 1", len(rec.Logs), len(rec.Exceptions))
	}
	for i, msg := range []string{"far future", "in window", "far past", "no time"} {
		if l := rec.Logs[i]; l.Message != msg {
			t.Fatalf("log %d is %+v, want %q", i, l, msg)
		}
	}
	if l := rec.Logs[1]; l.Time.UnixMilli() != inWindow {
		t.Fatalf("an in-window log time was not kept: %v, want %d ms", l.Time, inWindow)
	}
	for _, i := range []int{0, 2, 3} {
		if l := rec.Logs[i]; !l.Time.Equal(rec.Time) {
			t.Fatalf("log %d (%q) time %v, want the record's %v", i, l.Message, l.Time, rec.Time)
		}
	}
	if x := rec.Exceptions[0]; !x.Time.Equal(rec.Time) || x.Name != "TypeError" || x.Message != "boom" {
		t.Fatalf("exception %+v, want the record's time %v", x, rec.Time)
	}
	if s := recs[1]; s.TraceID != "00000000000000000000000000000001" {
		t.Fatalf("seed record: %+v", s)
	}
	within("seed record", recs[1].Time)
	var b strings.Builder
	h.tel.reg.WritePrometheus(&b)
	if strings.Contains(b.String(), "tw_logs_dropped_total{") {
		t.Fatalf("a record was dropped:\n%s", b.String())
	}
}

// A record emit cannot encode (none comes from a tenant since tenantTime,
// and hostd's own records carry its clock) is counted in tw.logs.dropped
// and said in the host's log, once: the loss is never silent (issue #1036).
func TestEmitCountsUnencodableRecord(t *testing.T) {
	t.Parallel()
	h, w := telHost(t, TelemetryOptions{RecordRate: 1e6, RecordBurst: 1e6})
	var logged bytes.Buffer
	h.log = slog.New(slog.NewTextHandler(&logged, nil))
	year10000 := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC) // encoding/json writes years 0 through 9999
	for i := 0; i < 3; i++ {
		h.tel.emit(w, &obs.Record{Time: year10000, Kind: obs.KindRequest, Path: "/lost"})
	}
	h.tel.emit(w, &obs.Record{Time: time.Now(), Kind: obs.KindRequest, Path: "/kept"})
	if recs := records(t, h.RequestLogPath("tnA", "web")); len(recs) != 1 || recs[0].Path != "/kept" {
		t.Fatalf("records: %+v", recs)
	}
	var b strings.Builder
	h.tel.reg.WritePrometheus(&b)
	if !strings.Contains(b.String(), `tw_logs_dropped_total{tw_tenant_id="tnA",tw_workload="web"} 3`) {
		t.Fatal(b.String())
	}
	if n := strings.Count(logged.String(), "not encodable"); n != 1 {
		t.Fatalf("%d log lines about the unencodable records, want 1:\n%s", n, logged.String())
	}
}
