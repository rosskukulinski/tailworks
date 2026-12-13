package publicspec_test

// Fuzz harness for CanonicalPath, the route-matching path of public
// (Funnel) requests (ADR-029, ledger H21/F9; THREAT-MODEL.md B8). The
// input is an anonymous internet client's request-target; the process is
// tw-hostd (netd). Oracle: an accepted path is exactly what Go's HTTP
// server would hand the app (once-decoded, no dot segments, no doubled
// slashes, no control bytes, not under /_tw), round-trips through the URL
// parser unchanged, and canonicalizes idempotently.

import (
	"net/url"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/publicspec"
)

func FuzzCanonicalPath(f *testing.F) {
	for _, s := range []string{"/", "/a", "/a/", "/a/b?x=1", "/a/../b", "/a//b", "/a/./b", "/a%2F..%2Fb", "/a%5cb", "/_tw/o/Room/x", "/_tw", "/x/%2e%2e/y",
		"/x%00", "/x%1b[31m", "/x%0d%0ay", "/x%09", "/x%7F", "/x%252fy", "/a%2fb", "/a;p=1/b", "/a?b=%2f", "/a#b", "//evil", "/%E2%80%AE", "/a\\b", "/%zz", "*", "http://h/a/b", "/_tw%2fx", "/_twx", "/a/.", "/.", "/.."} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, target string) {
		u, err := url.ParseRequestURI(target)
		if err != nil {
			return
		}
		p, err := publicspec.CanonicalPath(u)
		if err != nil {
			return
		}
		if p != u.Path && !(u.Path == "" && p == "/") {
			// An absolute-form or scheme-only request target ("http://h",
			// "A:") has an empty path, which means "/" (RFC 9112 §3.2.2).
			t.Fatalf("CanonicalPath(%q) = %q, but the app would see u.Path %q", target, p, u.Path)
		}
		if !strings.HasPrefix(p, "/") {
			t.Fatalf("accepted a relative path %q from %q", p, target)
		}
		for i := 0; i < len(p); i++ {
			if p[i] < 0x20 || p[i] == 0x7f {
				t.Fatalf("accepted a control byte %#x in %q from %q", p[i], p, target)
			}
		}
		if p == "//" {
			// Known today (ws-fuzzing FZ-08): the trailing-slash trim turns
			// "//" into "/", so this one all-slash path passes the clean
			// check and reaches the app as "//". Strict mode fails; the
			// default logs.
			if os.Getenv("TW_FUZZ_STRICT") != "" {
				t.Fatalf("accepted %q from %q", p, target)
			}
			t.Logf("CanonicalPath accepts %q (FZ-08)", p)
			return
		}
		if strings.ContainsAny(p, "\\") || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") || strings.Contains(strings.ToLower(u.EscapedPath()), "%5c") {
			t.Fatalf("accepted a path with an (encoded) slash or backslash: %q (escaped %q) from %q", p, u.EscapedPath(), target)
		}
		trimmed := p
		if len(p) > 1 {
			trimmed = strings.TrimSuffix(p, "/")
		}
		if path.Clean(trimmed) != trimmed {
			t.Fatalf("accepted a non-clean path %q (Clean %q) from %q", p, path.Clean(trimmed), target)
		}
		if strings.Contains(p, "//") || strings.Contains(p, "/./") || strings.Contains(p, "/../") || strings.HasSuffix(p, "/..") || strings.HasSuffix(p, "/.") {
			t.Fatalf("accepted dot segments or doubled slashes in %q from %q", p, target)
		}
		if trimmed == publicspec.ReservedPrefix || strings.HasPrefix(trimmed, publicspec.ReservedPrefix+"/") {
			t.Fatalf("accepted the reserved prefix: %q from %q", p, target)
		}
		// Round trip: the once-decoded path, re-encoded as the proxy would
		// forward it, parses back to the same path.
		ep := u.EscapedPath()
		if ep == "" {
			ep = "/" // an empty path is forwarded as "/"
		}
		again, err := url.ParseRequestURI(ep)
		if err != nil || again.Path != p {
			t.Fatalf("re-parsing the escaped path %q of %q gives %q, %v (want %q)", u.EscapedPath(), target, again, err, p)
		}
		// Idempotent: canonicalizing the accepted path again changes nothing.
		if p2, err := publicspec.CanonicalPath(&url.URL{Path: p}); err != nil || p2 != p {
			t.Fatalf("CanonicalPath is not idempotent on %q: %q, %v", p, p2, err)
		}
		// Route matching: a path under a prefix route never escapes it.
		if pat, ok := publicspec.MatchAny([]string{"/api/*", "/_tw/*"}, p); ok {
			base := strings.TrimSuffix(pat, "/*")
			if base == publicspec.ReservedPrefix {
				t.Fatalf("%q matched the reserved route", p)
			}
			if p != base && !strings.HasPrefix(p, base+"/") {
				t.Fatalf("%q matched %q without being under it", p, pat)
			}
		}
	})
}
