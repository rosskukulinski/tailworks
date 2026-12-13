package hostd

// Fuzz harness for what hostd takes from the platform worker's POST
// /v1/tail and /v1/spans (THREAT-MODEL.md B1: the other side is tenant
// code's workerd process; issue #944). hostAPI needs an http.ResponseWriter
// and a live instance, so the harness runs its decode and then the same
// tail and runtimeSpans calls, on a Host whose telemetry pipeline is never
// started. Oracles: no body makes the pipeline panic or grow its join
// tables past maxPending; every record it holds for joining is, after
// Bound, within the record limits (the short tenant strings cut to
// obs.MaxFieldBytes, #1010) and renders through Record.Text to a string a
// terminal would not interpret; the metrics the events feed are valid
// Prometheus text, one series per distinct label set (the series key is
// injective, #1011); every record marshals to one JSON line, with every
// time in it within tenantTimeWindow of the host's clock (#1036). The
// seeds unbounded-outcome, nul-label-collision and time-year-out-of-range
// are the inputs that found #1010, #1011 and #1036, fixed by #1015, #1018
// and the tenantTime bound.

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/internal/obs"
	"github.com/rosskukulinski/tailworks/internal/termsafe"
)

// tailBody is the shape hostAPI decodes.
type tailBody struct {
	As     *attested     `json:"as"`
	Events []tailEvent   `json:"events"`
	Spans  []runtimeSpan `json:"spans"`
}

// fuzzTelHost is telHost for a fuzz iteration: no per-iteration TempDir,
// a record rate of one per iteration (what reaches the request log is
// dropped after the first, so the disk stays bounded with the 1 MiB
// rotation), joins that wait (so the records stay inspectable), and an app
// with one class so an attested facet can be exercised.
func fuzzTelHost(dir string) (*Host, *workload, *instance) {
	w := &workload{tenantID: "tnA", name: "web"}
	inst := &instance{w: w, dir: dir, depID: "d1", app: &bundle.App{Classes: map[string]*bundle.Class{"Obj": {Name: "Obj"}}}}
	w.active = inst
	h := &Host{cfg: Config{HostID: "h1", DataDir: dir, Telemetry: TelemetryOptions{RecordRate: 1, RecordBurst: 1, RecordFileMax: 1 << 20, JoinWait: time.Hour}},
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), workloads: map[string]*workload{"tnA/web": w}, objects: map[string]*object{}, byKey: map[string]*object{}}
	h.tel = newTelemetry(h)
	return h, w, inst
}

// promLineRE is one sample of the Prometheus text exposition: a metric
// name, optional labels whose values escape backslash, quote and newline,
// and a value.
var promLineRE = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*(\{[a-zA-Z_][a-zA-Z0-9_]*="(?:[^"\\\n]|\\["\\n])*"(?:,[a-zA-Z_][a-zA-Z0-9_]*="(?:[^"\\\n]|\\["\\n])*")*\})? (?:-?[0-9]+(?:\.[0-9]+)?(?:e[+-]?[0-9]+)?|[+-]Inf|NaN)$`)

func FuzzTailBody(f *testing.F) {
	dir := f.TempDir()
	const tp = `"traceparent":"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"`
	for _, s := range []string{
		`{"events":[{"time":1765000000000,"outcome":"ok","event":"fetch","method":"GET","path":"/x","status":200,` + tp + `,"logs":[{"t":1,"level":"log","msg":"hi"}],"exceptions":[{"t":2,"name":"TypeError","message":"boom","stack":"    at f (x.js:1:2)"}]}]}`,
		`{"as":{"class":"Obj","name":"a"},"events":[{"outcome":"ok","event":"alarm","method":"__tw_alarm","entrypoint":"Obj"}]}`,
		`{"as":{"class":"Nope","name":"a"},"events":[{"outcome":"ok","event":"rpc","method":"ping","entrypoint":"Plain","model":"durableObject","doId":"abc"}]}`,
		`{"events":[{"outcome":"ok","event":"scheduled",` + tp + `}]}`,
		`{"events":[{"outcome":"ok","event":"fetch","model":"durableObject","entrypoint":"Obj","route":{"kind":"object","class":"Obj","name":"carol"},` + tp + `}]}`,
		`{"spans":[{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736","spanId":"00f067aa0ba902b7","name":"x","start":1765000000000,"end":1765000000010,"kind":"server","attrs":{"tw.trigger":"rpc","rpc.method":"ping","tw.do.class":"Plain","tw.do.id":"abc","http.response.status_code":200}}]}`,
		`{"events":[{"outcome":"\u001b[2J\u202e","event":"a\nb","path":"/\u009b","logs":[{"level":"\r","msg":"\u0007"}]}]}`,
		`{"events":[{"event":"a\u0000b","outcome":"c"},{"event":"a","outcome":"b\u0000c"}]}`,
		`{"events":[{"outcome":"` + strings.Repeat("o", 300) + `","event":"fetch",` + tp + `}]}`,
		`{"events":[{"time":1e300,"logs":[{"t":-1e300}],"exceptions":[{"t":1e19}]}],"spans":[{"start":1e300,"end":-1}]}`,
		`{"events":[{"status":-1,"truncated":true,"logs":[` + strings.Repeat(`{"msg":"m"},`, 200) + `{}]}]}`,
		`{"events":null,"spans":null,"as":null}`, `[]`, `null`, `{`, `{"events":[1]}`, `{"events":[{}]} trailing`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		var b tailBody
		if json.NewDecoder(io.LimitReader(bytes.NewReader(body), maxTailBody)).Decode(&b) != nil {
			return // hostAPI answers 400
		}
		h, w, inst := fuzzTelHost(dir)
		tel := h.tel
		defer func() {
			tel.mu.Lock()
			tel.pending, tel.entries = map[string]*pendingHalf{}, nil
			tel.mu.Unlock()
			tel.close()
		}()
		if b.As != nil && inst.app.Classes[b.As.Class] == nil {
			b.As = nil
		}
		wantSeries := map[[3]string]bool{}
		for i := range b.Events {
			ev := &b.Events[i]
			class := ""
			switch {
			case b.As != nil:
				class = b.As.Class
			case ev.Model == "durableObject":
				class = ev.Entrypoint
			}
			labels := obs.Record{Class: class, Event: ev.Event, Outcome: ev.Outcome}
			labels.Bound() // tail bounds the record before it labels the series
			wantSeries[[3]string{labels.Class, labels.Event, labels.Outcome}] = true
			tel.tail(inst, b.As, ev)
		}
		tel.runtimeSpans(inst, b.As, b.Spans)

		// The join tables are bounded, and what they hold is a record `tw
		// logs` could show.
		tel.mu.Lock()
		var recs []*obs.Record
		for _, p := range tel.pending {
			recs = append(recs, p.rec)
		}
		nPending, entries := len(tel.pending), tel.entries
		tel.mu.Unlock()
		if nPending > maxPending {
			t.Fatalf("%d halves pending, max %d", nPending, maxPending)
		}
		if entries != nil {
			entries.mu.Lock()
			if entries.n > maxPending {
				t.Fatalf("%d entries pending, max %d", entries.n, maxPending)
			}
			for _, rs := range entries.recs {
				for _, r := range rs {
					recs = append(recs, r.rec)
				}
			}
			entries.mu.Unlock()
		}
		for _, rec := range recs {
			checkTailRecord(t, w, rec)
		}

		// The metrics the events fed: valid exposition, one series per
		// distinct label set.
		var out strings.Builder
		if err := tel.reg.WritePrometheus(&out); err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(out.String(), "\n") {
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if !promLineRE.MatchString(line) {
				t.Fatalf("a metrics line a scraper would refuse: %q", line)
			}
		}
		for _, md := range tel.reg.Snapshot(nil) {
			if md.Name != "tw.invocations" {
				continue
			}
			if len(wantSeries) <= obs.DefaultSeriesLimit && len(md.Points) != len(wantSeries) {
				t.Fatalf("%d invocation series for %d distinct (class, event, outcome) label sets", len(md.Points), len(wantSeries))
			}
		}
	})
}

// checkTailRecord: the record is the workload's; every time in it is
// within tenantTimeWindow of the host's clock; and after Bound (what emit
// applies before writing) it is within the record limits, renders to a
// terminal-safe Text and marshals to one JSON line.
func checkTailRecord(t *testing.T, w *workload, rec *obs.Record) {
	t.Helper()
	if rec.Tenant != w.tenantID || rec.Workload != w.name || rec.Kind != obs.KindInvocation {
		t.Fatalf("record attributed to %s/%s kind %q, want %s/%s invocation", rec.Tenant, rec.Workload, rec.Kind, w.tenantID, w.name)
	}
	// The tenant's timestamps count only within tenantTimeWindow of the
	// host's clock (#1036): the record marshals (below), and its times mean
	// something to `tw logs`.
	now := time.Now()
	within := func(what string, tm time.Time) {
		if d := tm.Sub(now); d < -tenantTimeWindow-time.Minute || d > tenantTimeWindow+time.Minute {
			t.Fatalf("%s time %v is %v from the host's clock", what, tm, d)
		}
	}
	within("record", rec.Time)
	for _, l := range rec.Logs {
		within("log line", l.Time)
	}
	for _, e := range rec.Exceptions {
		within("exception", e.Time)
	}
	rec.Bound()
	if len(rec.Logs) > obs.MaxLogLines || len(rec.Exceptions) > obs.MaxExceptions || len(rec.Path) > 2048 {
		t.Fatalf("after Bound: %d logs, %d exceptions, %d-byte path", len(rec.Logs), len(rec.Exceptions), len(rec.Path))
	}
	total := 0
	for _, l := range rec.Logs {
		if len(l.Message) > obs.MaxLogLineBytes {
			t.Fatalf("a %d-byte log line after Bound", len(l.Message))
		}
		total += len(l.Message)
		if len(l.Level) > obs.MaxLevelBytes {
			t.Fatalf("a %d-byte log level after Bound, max %d", len(l.Level), obs.MaxLevelBytes)
		}
	}
	if total > obs.MaxLogBytes {
		t.Fatalf("%d log bytes after Bound", total)
	}
	for _, e := range rec.Exceptions {
		if len(e.Stack) > obs.MaxStackBytes || len(e.Name) > 256 || len(e.Message) > obs.MaxLogLineBytes {
			t.Fatalf("exception after Bound: %d-byte name, %d-byte message, %d-byte stack", len(e.Name), len(e.Message), len(e.Stack))
		}
	}
	for name, v := range map[string]string{"event": rec.Event, "entrypoint": rec.Entrypoint, "outcome": rec.Outcome, "method": rec.Method,
		"class": rec.Class, "name": rec.Name, "durableObjectId": rec.DurableObjectID} {
		if len(v) > obs.MaxFieldBytes {
			t.Fatalf("record %s is %d bytes after Bound, max %d", name, len(v), obs.MaxFieldBytes)
		}
	}
	out := rec.Text()
	if safe := termsafe.Text(out); safe != out {
		t.Fatalf("Text renders something a terminal would interpret:\n%q\n%q", out, safe)
	}
	if b, err := json.Marshal(rec); err != nil || bytes.IndexByte(b, '\n') >= 0 {
		t.Fatalf("record is not one JSON line: %v %q", err, b)
	}
}
