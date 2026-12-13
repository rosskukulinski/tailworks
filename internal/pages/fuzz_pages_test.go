package pages_test

// Fuzz harness for the Pages routing inputs a tenant's project supplies
// (ADR-051): _routes.json and the route table Patterns compiles into
// run_worker_first patterns. Oracle: no panics, Cloudflare's rule limit is
// honoured, every pattern starts with "/" and Patterns is deterministic.

import (
	"reflect"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/pages"
)

func FuzzParseRoutesJSON(f *testing.F) {
	for _, s := range []string{`{"version":1,"include":["/*"],"exclude":["/static/*"]}`, `{"version":1,"include":[]}`, `{"version":2,"include":["/"]}`, `{"version":1,"include":["x"]}`, `[]`, ``} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := pages.ParseRoutesJSON(b)
		if err != nil {
			return
		}
		ps := r.Patterns()
		if len(ps) == 0 || len(ps) > pages.MaxRules {
			t.Fatalf("%d patterns from %s", len(ps), b)
		}
		for _, p := range ps {
			if !strings.HasPrefix(strings.TrimPrefix(p, "!"), "/") {
				t.Fatalf("pattern %q does not start with /", p)
			}
		}
	})
}

func FuzzPatterns(f *testing.F) {
	f.Add("/api/:id", "/api", false, "/files/:path*", "/files", false, "/", "/", true)
	f.Add("/a/b", "/a", true, "/a/b/c", "/a/b", false, "/", "/", false)
	f.Fuzz(func(t *testing.T, r1, m1 string, mw1 bool, r2, m2 string, mw2 bool, r3, m3 string, mw3 bool) {
		routes := []pages.Route{{File: "a", RoutePath: r1, MountPath: m1, Middleware: mw1}, {File: "b", RoutePath: r2, MountPath: m2, Middleware: mw2}, {File: "c", RoutePath: r3, MountPath: m3, Middleware: mw3}}
		ps := pages.Patterns(routes)
		if len(ps) > pages.MaxRules {
			t.Fatalf("%d patterns", len(ps))
		}
		if again := pages.Patterns(routes); !reflect.DeepEqual(ps, again) {
			t.Fatalf("Patterns is not deterministic: %v vs %v", ps, again)
		}
		for i := 1; i < len(ps); i++ {
			if ps[i-1] >= ps[i] {
				t.Fatalf("patterns not sorted/deduplicated: %v", ps)
			}
		}
	})
}
