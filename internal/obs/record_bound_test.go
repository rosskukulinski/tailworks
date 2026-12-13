package obs

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestRecordBoundFields: Bound cuts the short tenant-supplied strings
// (some become metrics label values) and each log line's level (#1010).
func TestRecordBoundFields(t *testing.T) {
	long := strings.Repeat("é", 300) // 600 bytes, two per rune
	r := Record{
		Event:           long,
		Entrypoint:      long,
		Outcome:         long,
		Method:          long,
		Class:           long,
		Name:            long,
		DurableObjectID: long,
		Logs:            []LogLine{{Level: long, Message: "hi"}},
	}
	r.Bound()
	for name, v := range map[string]string{
		"event":           r.Event,
		"entrypoint":      r.Entrypoint,
		"outcome":         r.Outcome,
		"method":          r.Method,
		"class":           r.Class,
		"name":            r.Name,
		"durableObjectId": r.DurableObjectID,
	} {
		if len(v) > MaxFieldBytes || !utf8.ValidString(v) || !strings.HasSuffix(v, "…") {
			t.Errorf("%s: %d bytes, valid=%v, %q…", name, len(v), utf8.ValidString(v), v[:min(len(v), 16)])
		}
	}
	if l := r.Logs[0].Level; len(l) > MaxLevelBytes || !utf8.ValidString(l) {
		t.Errorf("level: %d bytes, valid=%v", len(l), utf8.ValidString(l))
	}
	if r.Logs[0].Message != "hi" {
		t.Errorf("message changed: %q", r.Logs[0].Message)
	}

	// Short values are left alone.
	s := Record{Event: "fetch", Outcome: "ok", Method: "GET", Class: "Room", Name: "lobby", Logs: []LogLine{{Level: "warn"}}}
	s.Bound()
	if s.Event != "fetch" || s.Outcome != "ok" || s.Method != "GET" || s.Class != "Room" || s.Name != "lobby" || s.Logs[0].Level != "warn" {
		t.Errorf("short record changed: %+v", s)
	}
}
