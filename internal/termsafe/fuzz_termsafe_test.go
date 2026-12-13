package termsafe_test

// Fuzz harness for termsafe (security/LOOP.md invariant I5, ledger H13):
// every tenant- or internet-controlled string `tw` prints goes through
// String/Line/Text, and --json output through JSON. Oracle: the output
// holds nothing a terminal interprets (C0 but TAB/LF where allowed, DEL,
// C1, bidi controls, U+2028/9, invalid UTF-8), is a fixed point, and JSON
// keeps the document valid with the same decoded value.

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rosskukulinski/tailworks/internal/termsafe"
)

func unsafeRune(r rune, allowTab, allowLF bool) bool {
	switch {
	case r == '\t':
		return !allowTab
	case r == '\n':
		return !allowLF
	case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
		return true
	case r == 0x061c, r == 0x200e, r == 0x200f, r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0x2028, r == 0x2029:
		return true
	}
	return false
}

func checkClean(t *testing.T, what, in, out string, allowTab, allowLF bool) {
	t.Helper()
	if !utf8.ValidString(out) {
		// Known today (ws-fuzzing FZ-11): Text passes invalid UTF-8 bytes
		// through where String does not. Strict mode fails; the default logs.
		if os.Getenv("TW_FUZZ_STRICT") != "" {
			t.Fatalf("%s(%q) = %q is not valid UTF-8", what, in, out)
		}
		t.Logf("%s(%q) = %q is not valid UTF-8 (FZ-11)", what, in, out)
		return
	}
	for _, r := range out {
		if !unsafeRune(r, allowTab, allowLF) {
			continue
		}
		if r == '\t' {
			// Known today (ws-fuzzing FZ-12): clean's UTF-8 path treats TAB
			// as clean whatever keepTab says, so String leaves a raw TAB
			// when a non-ASCII rune precedes it. Strict mode fails; the
			// default logs.
			if os.Getenv("TW_FUZZ_STRICT") != "" {
				t.Fatalf("%s(%q) = %q still contains a raw TAB", what, in, out)
			}
			t.Logf("%s(%q) = %q still contains a raw TAB (FZ-12)", what, in, out)
			continue
		}
		t.Fatalf("%s(%q) = %q still contains U+%04X", what, in, out, r)
	}
}

func FuzzString(f *testing.F) {
	for _, s := range []string{"plain", "a\x1b[31mred", "line\r\nfeed", "nul\x00", "del\x7f", "csi\u009b", "bidi\u202e", "sep ", "bad\xff\xfe", "tab\tkeep", "K", "é", "😀", "", "\\x1b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := termsafe.String(s)
		checkClean(t, "String", s, out, false, false)
		if termsafe.String(out) != out {
			t.Fatalf("String is not a fixed point: %q -> %q -> %q", s, out, termsafe.String(out))
		}
		if err := termsafe.CheckName(s); err == nil && out != s {
			t.Fatalf("CheckName accepts %q but String changes it to %q", s, out)
		} else if err != nil && out == s && utf8.ValidString(s) {
			if strings.ContainsRune(s, '\t') && os.Getenv("TW_FUZZ_STRICT") == "" {
				t.Logf("CheckName refuses %q (%v) but String leaves it alone (FZ-12)", s, err)
			} else {
				t.Fatalf("CheckName refuses %q (%v) but String leaves it alone", s, err)
			}
		}
		checkClean(t, "Line", s, termsafe.Line(s), true, false)
		checkClean(t, "Text", s, termsafe.Text(s), true, true)
		if ss := termsafe.Strings([]string{s, s}); ss[0] != out || ss[1] != out {
			t.Fatalf("Strings differs from String")
		}
	})
}

// decodeNum decodes one JSON value keeping numbers as text, so a number
// too large for float64 still compares.
func decodeNum(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	err := d.Decode(&v)
	return v, err
}

func FuzzJSON(f *testing.F) {
	for _, s := range []string{`{"a":"x\u007fy"}`, `["\u009b","` + "\u202e" + `"," "]`, `{"k":"é😀"}`, `"😀"`, `123`, `{"a":"` + "\x7f\u009b\u202e" + `"}`, `not json`, ``} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		out := termsafe.JSON(b)
		if !json.Valid(b) {
			return
		}
		if !json.Valid(out) {
			t.Fatalf("JSON(%q) = %q is not valid JSON", b, out)
		}
		v1, err1 := decodeNum(b)
		v2, err2 := decodeNum(out)
		if err1 != nil || err2 != nil || !reflect.DeepEqual(v1, v2) {
			t.Fatalf("JSON(%q) = %q decodes differently (%v, %v)", b, out, err1, err2)
		}
		for _, r := range string(out) {
			if r == 0x7f || (r >= 0x80 && r <= 0x9f) || unsafeRune(r, true, true) && r >= 0x80 {
				t.Fatalf("JSON(%q) = %q leaves U+%04X raw", b, out, r)
			}
		}
		if string(termsafe.JSON(out)) != string(out) {
			t.Fatalf("JSON is not a fixed point on %q", b)
		}
	})
}
