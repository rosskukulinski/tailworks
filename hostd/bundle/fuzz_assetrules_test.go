package bundle_test

// Fuzz harness for the static-assets control files (_redirects, _headers;
// ADR-050) that a tenant's bundle carries and whose compiled rules hostd
// hands to the generated router Worker (hostd/gen/js/assets.js). Oracle:
// the parsers never panic, respect their line and rule limits, and every
// compiled pattern is a regular expression that compiles (Go's RE2 syntax
// is a subset of JavaScript's for what compilePattern emits: anchors,
// quoted literals and named groups).

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
)

func FuzzParseRedirects(f *testing.F) {
	for _, s := range []string{"/old /new 301\n/a/* /b/:splat\n/u/:id /users/:id 302\n", "# c\n\n/x https://e.com/x 200\n", "/x /y 999\n", "/x\n", "/a*b* /c\n", "/:splat /x\n", "/:a/:a /x\n", "https://d/x /y\n", "/x /:nope\n", strings.Repeat("a", 1001) + " /b\n", "/\u202e /x\n", "/x\x00 /y\n"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		rs, err := bundle.ParseRedirects(b)
		if err != nil {
			return
		}
		for _, r := range rs {
			// Invalid UTF-8 would turn into U+FFFD in the JSON the router
			// gets, so it would match a different path than the file names.
			if !utf8.ValidString(r.From) || !utf8.ValidString(r.To) {
				t.Fatalf("redirect rule %q -> %q holds invalid UTF-8", r.From, r.To)
			}
			if _, err := regexp.Compile(r.RE); err != nil {
				t.Fatalf("redirect %q compiled to a regexp that does not compile: %q: %v", r.From, r.RE, err)
			}
			if !strings.HasPrefix(r.RE, "^") || !strings.HasSuffix(r.RE, "$") {
				t.Fatalf("redirect %q compiled to an unanchored regexp %q", r.From, r.RE)
			}
			switch r.Status {
			case 200, 301, 302, 303, 307, 308:
			default:
				t.Fatalf("redirect status %d accepted", r.Status)
			}
			if r.Status == 200 && !strings.HasPrefix(r.To, "/") {
				t.Fatalf("a 200 rewrite to %q accepted", r.To)
			}
			if strings.ContainsAny(r.From+r.To, "\r\n") {
				t.Fatalf("line breaks in rule %+v", r)
			}
			// The router's Headers API refuses a Location holding a control
			// byte, so such a rule would 500 its own path.
			checkControl(t, "redirect", r.From, r.To)
		}
	})
}

func checkControl(t *testing.T, what, a, b string) {
	t.Helper()
	for _, s := range []string{a, b} {
		for _, c := range s {
			if c < 0x20 || c == 0x7f {
				t.Fatalf("%s rule accepted control byte %#x in %q / %q", what, c, a, b)
			}
		}
	}
}

func FuzzParseHeaders(f *testing.F) {
	for _, s := range []string{"/*\n  X-Frame-Options: DENY\n  ! Server\n/a/:id\n\tCache-Control: max-age=1\n", "  X: y\n", "/x\n  bad header\n", "/x\n  X-A: a\n  X-A: b\n", "/x\n  :\n", "/x\n  X: " + strings.Repeat("v", 2000) + "\n"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		hs, err := bundle.ParseHeaders(b)
		if err != nil {
			return
		}
		if len(hs) > bundle.MaxHeaderRules {
			t.Fatalf("%d header rules accepted", len(hs))
		}
		for _, h := range hs {
			if !utf8.ValidString(h.Path) {
				t.Fatalf("header rule path %q holds invalid UTF-8", h.Path)
			}
			checkControl(t, "header path", h.Path, "")
			if _, err := regexp.Compile(h.RE); err != nil {
				t.Fatalf("header path %q compiled to %q: %v", h.Path, h.RE, err)
			}
			for _, kv := range h.Set {
				if kv[0] == "" || strings.ContainsAny(kv[0], "\r\n:") || strings.Contains(kv[1], "\n") {
					t.Fatalf("header rule accepted name %q value %q", kv[0], kv[1])
				}
				if !utf8.ValidString(kv[1]) {
					t.Fatalf("header rule accepted value %q holding invalid UTF-8", kv[1])
				}
				checkControl(t, "header", kv[0], kv[1])
				if strings.ContainsAny(kv[0], " \t") {
					t.Fatalf("header name with whitespace accepted: %q", kv[0])
				}
			}
			for _, u := range h.Unset {
				if u == "" || strings.ContainsAny(u, "\r\n:") {
					t.Fatalf("header unset accepted %q", u)
				}
				checkControl(t, "unset", u, "")
			}
		}
	})
}
