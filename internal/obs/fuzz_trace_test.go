package obs_test

// Fuzz harnesses for what hostd parses out of tenant telemetry and shows
// the operator (THREAT-MODEL.md B1; issue #944): the W3C traceparent a
// tail event carries, the `tw logs` filter from query parameters, and the
// request record's bounds and terminal rendering. Oracles: ParseTraceparent
// accepts exactly the W3C grammar (differential against a regexp model)
// and round-trips through String; ParseFilter never panics and round-trips
// through Values; after Bound a record is within the documented limits and
// Text renders nothing a terminal would interpret.

import (
	"bytes"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rosskukulinski/tailworks/internal/obs"
	"github.com/rosskukulinski/tailworks/internal/termsafe"
)

// traceparentRE is the W3C Trace Context grammar: version, trace-id,
// parent-id and flags in lowercase hex, and for a version other than 00
// optionally more fields after another dash.
var traceparentRE = regexp.MustCompile(`(?s)^([0-9a-f]{2})-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})(-.*)?$`)

// modelTraceparent is the specification ParseTraceparent is checked
// against: the grammar, version ff and all-zero IDs refused, version 00
// exactly 55 bytes. Both sides trim surrounding whitespace.
func modelTraceparent(s string) (obs.TraceContext, bool) {
	s = strings.TrimSpace(s)
	m := traceparentRE.FindStringSubmatch(s)
	if m == nil || m[1] == "ff" || (m[1] == "00" && m[5] != "") || m[2] == strings.Repeat("0", 32) || m[3] == strings.Repeat("0", 16) {
		return obs.TraceContext{}, false
	}
	return obs.TraceContext{TraceID: m[2], SpanID: m[3], Flags: m[4]}, true
}

func FuzzParseTraceparent(f *testing.F) {
	const tid, sid = "4bf92f3577b34da6a3ce929d0e0e4736", "00f067aa0ba902b7"
	for _, s := range []string{
		"00-" + tid + "-" + sid + "-01",
		"00-" + tid + "-" + sid + "-00",
		"cc-" + tid + "-" + sid + "-01-extra",
		"cc-" + tid + "-" + sid + "-01",
		"cc-" + tid + "-" + sid + "-01x",
		"ff-" + tid + "-" + sid + "-01",
		"00-" + strings.Repeat("0", 32) + "-" + sid + "-01",
		"00-" + tid + "-" + strings.Repeat("0", 16) + "-01",
		"00-" + strings.ToUpper(tid) + "-" + sid + "-01",
		"00-" + tid + "-" + sid + "-01-x",
		"  00-" + tid + "-" + sid + "-01\r\n",
		"\u00a000-" + tid + "-" + sid + "-01\u2028",
		"00-" + tid + "-" + sid + "-0g",
		"00_" + tid + "-" + sid + "-01",
		"0-" + tid + "-" + sid + "-01",
		"", "garbage", strings.Repeat("0", 55),
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, ok := obs.ParseTraceparent(s)
		want, wantOK := modelTraceparent(s)
		if ok != wantOK || got != want {
			t.Fatalf("ParseTraceparent(%q) = %+v, %v; the W3C grammar says %+v, %v", s, got, ok, want, wantOK)
		}
		if !ok {
			return
		}
		if !got.Valid() || !obs.ValidTraceID(got.TraceID) || !obs.ValidSpanID(got.SpanID) {
			t.Fatalf("accepted %q but its IDs are not valid: %+v", s, got)
		}
		if again, ok := obs.ParseTraceparent(got.String()); !ok || again != got {
			t.Fatalf("%+v does not round-trip through String %q: %+v, %v", got, got.String(), again, ok)
		}
	})
}

// validStatus is the filter's status grammar: a code in [100, 599] (as
// strconv.Atoi reads it) or a class 1xx..5xx.
func validStatus(s string) bool {
	if len(s) == 3 && (s[1:] == "xx" || s[1:] == "XX") && s[0] >= '1' && s[0] <= '5' {
		return true
	}
	n, err := strconv.Atoi(s)
	return err == nil && n >= 100 && n <= 599
}

// FuzzParseFilter: ParseFilter never panics; it refuses exactly a bad
// status or a value over 256 bytes (after the trace is lowercased); what
// it accepts round-trips through Values; Match never panics on it and an
// empty filter matches everything.
func FuzzParseFilter(f *testing.F) {
	f.Add("o-1", "404", "ok", "alice", "ABCDEF", "1")
	f.Add("Obj/a", "5xx", "exception", "", "", "true")
	f.Add("", "4XX", "", "node", "x", "0")
	f.Add("", "99", "", "", "", "")
	f.Add("", "600", "", "", "", "")
	f.Add("", "+404", "", "", "", "")
	f.Add("", "xx", "", "", strings.Repeat("t", 257), "")
	f.Add("", "", "", "", strings.Repeat("İ", 128), "")
	f.Add("", "", "", "", "", "")
	f.Fuzz(func(t *testing.T, object, status, outcome, caller, trace, errs string) {
		q := url.Values{}
		for k, v := range map[string]string{"object": object, "status": status, "outcome": outcome, "caller": caller, "trace": trace, "errors": errs} {
			if v != "" {
				q.Set(k, v)
			}
		}
		fl, err := obs.ParseFilter(q)
		wantErr := (status != "" && !validStatus(status)) || len(object) > 256 || len(outcome) > 256 || len(caller) > 256 || len(strings.ToLower(trace)) > 256
		if (err != nil) != wantErr {
			t.Fatalf("ParseFilter(%v) = %+v, %v; want error %v", q, fl, err, wantErr)
		}
		if err != nil {
			if !fl.Empty() {
				t.Fatalf("an error came with a filter: %+v", fl)
			}
			return
		}
		if fl.Trace != strings.ToLower(trace) || fl.Errors != (errs == "1" || errs == "true") {
			t.Fatalf("filter %+v from %v", fl, q)
		}
		again, err := obs.ParseFilter(fl.Values())
		if err != nil || again != fl {
			t.Fatalf("filter does not round-trip through Values: %+v -> %v -> %+v, %v", fl, fl.Values(), again, err)
		}
		recs := []*obs.Record{{}, {Status: 404, Outcome: "exception", Caller: &obs.Caller{User: "u"}, TraceID: "abc", Class: "C", Name: "n", Object: "o-1"}}
		for _, r := range recs {
			if m := fl.Match(r); fl.Empty() && !m {
				t.Fatalf("the empty filter refused %+v", r)
			}
		}
	})
}

// FuzzRecordRender: for any strings in a record, Bound keeps the
// documented limits and Text (what `tw logs` prints) is a fixed point of
// termsafe.Text: nothing in it moves the cursor, recolours the terminal
// or reorders what the operator reads; the JSON line is one line.
func FuzzRecordRender(f *testing.F) {
	f.Add("GET", "/x", "ok", "fetch", "Obj", "a", "log", "hello", "TypeError", "boom", "    at f (x.js:1:2)\n    at g (y.js:3:4)", 1)
	f.Add("GET", "/\x1b[2J", "ok\n", "fetch\r", "Obj\u202e", "\u009b", "\u2028", "line1\nline2\ttab", "E", "m\x00", "\x1b]8;;http://x\x07link\x1b]8;;\x07", 200)
	f.Add("", strings.Repeat("p", 5000), "", "", "", "", "", strings.Repeat("m", 5000), "", "", strings.Repeat("s\n", 3000), 3)
	f.Add("\xff\xfe", "\xc3", "\xed\xa0\x80", "", "", "", "", "\x80", "", "", "", 1)
	f.Add("POST", "/a", "exception", "alarm", "C", "n", "error", "", "", "", "", 0)
	f.Fuzz(func(t *testing.T, method, path, outcome, event, class, name, level, msg, excName, excMsg, stack string, n int) {
		n = (n%300 + 300) % 300
		rec := &obs.Record{Time: time.Unix(1_765_000_000, 0), Kind: obs.KindRequest, Method: method, Path: path, Status: 200, Outcome: outcome,
			Event: event, Class: class, Name: name, TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", Caller: &obs.Caller{User: "alice@example.com"}}
		for i := 0; i < n; i++ {
			rec.Logs = append(rec.Logs, obs.LogLine{Level: level, Message: msg})
		}
		for i := 0; i < n%12; i++ {
			rec.Exceptions = append(rec.Exceptions, obs.Exception{Name: excName, Message: excMsg, Stack: stack})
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
		}
		if total > obs.MaxLogBytes {
			t.Fatalf("%d log bytes after Bound", total)
		}
		for _, e := range rec.Exceptions {
			if len(e.Stack) > obs.MaxStackBytes || len(e.Name) > 256 || len(e.Message) > obs.MaxLogLineBytes {
				t.Fatalf("exception after Bound: %d-byte name, %d-byte message, %d-byte stack", len(e.Name), len(e.Message), len(e.Stack))
			}
		}
		out := rec.Text()
		if !utf8.ValidString(out) {
			t.Fatalf("Text is not UTF-8: %q", out)
		}
		if safe := termsafe.Text(out); safe != out {
			t.Fatalf("Text renders something a terminal would interpret:\n%q\n%q", out, safe)
		}
		if b, err := json.Marshal(rec); err != nil || bytes.IndexByte(b, '\n') >= 0 {
			t.Fatalf("record is not one JSON line: %v %q", err, b)
		}
	})
}
