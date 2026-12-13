package compatflags_test

// Fuzz harness for the compatibility flags a tenant's deploy bundle lists
// (THREAT-MODEL.md B4; issue #337). mgmt refuses experimental flags early
// with InBundle, hostd with the same list at deploy; so InBundle must
// report exactly the experimental flags the config declares (read here
// with hujson, the CLI's parser, independently of hostd's), nothing a
// bundle hostd refuses, and only names from the list, sorted and unique.
//
// Known today: #922 (FZ-02), hostd's StripJSONC accepts a few documents
// hujson refuses, so InBundle can read flags out of a config the CLI can't.
// Logged here; the finding is gated (TW_FUZZ_STRICT=1) by hostd/bundle
// FuzzStripJSONC, which owns it.

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/internal/compatflags"
	"github.com/tailscale/hujson"
)

// checkListed: every reported flag is in Experimental, once, in order.
func checkListed(t *testing.T, what string, got []string) {
	t.Helper()
	if !slices.IsSorted(got) || len(slices.Compact(slices.Clone(got))) != len(got) {
		t.Fatalf("%s = %q: not sorted and unique", what, got)
	}
	for _, fl := range got {
		if !slices.Contains(compatflags.Experimental, fl) {
			t.Fatalf("%s reports %q, which Experimental doesn't list", what, fl)
		}
	}
}

func FuzzInBundle(f *testing.F) {
	f.Add(`{"name":"app","main":"index.js","compatibility_date":"2026-04-01","compatibility_flags":["nodejs_compat","unsafe_module","rtti_api","unsafe_module"]}`, "unsafe_module")
	f.Add(`{"name":"app","main":"index.js","compatibility_flags":["unsafe_module"]}`, "experimental") // an escaped spelling decodes to a listed flag
	f.Add(`{"name":"app","main":"index.js"}`, "")
	f.Add(`{"name":"app","main":"index.js","compatibility_flags":"unsafe_module"}`, "nodejs_compat")    // mistyped: hostd refuses the bundle
	f.Add(`{"name":"app","main":"missing.js","compatibility_flags":["webgpu"]}`, "webgpu")              // hostd refuses: no main module
	f.Add("{\"name\":\"app\",\"main\":\"index.js\",\"compatibility_flags\":[\"webgpu\",]}//", "webgpu") // #922 shape
	f.Add(``, "no_such_flag")
	f.Fuzz(func(t *testing.T, wrangler, flag string) {
		// IsExperimental is membership in the list (which must stay sorted
		// for its binary search); Filter keeps listed flags, sorted and
		// unique, and is idempotent.
		if got, want := compatflags.IsExperimental(flag), slices.Contains(compatflags.Experimental, flag); got != want {
			t.Fatalf("IsExperimental(%q) = %v, the list says %v", flag, got, want)
		}
		in := []string{flag, "unsafe_module", flag, "nodejs_compat"}
		out := compatflags.Filter(in)
		checkListed(t, "Filter", out)
		for _, fl := range out {
			if !slices.Contains(in, fl) {
				t.Fatalf("Filter(%q) invented %q", in, fl)
			}
		}
		if again := compatflags.Filter(out); !slices.Equal(again, out) {
			t.Fatalf("Filter is not idempotent: %q -> %q", out, again)
		}

		files := map[string][]byte{"index.js": []byte("export default {}")}
		if wrangler != "" {
			files["wrangler.jsonc"] = []byte(wrangler)
		}
		b, err := bundle.Pack(files)
		if err != nil {
			t.Fatal(err)
		}
		got := compatflags.InBundle(b)
		checkListed(t, "InBundle", got)
		app, perr := bundle.Parse(files)
		if perr != nil {
			if got != nil {
				t.Fatalf("InBundle = %q for a bundle hostd refuses (%v)", got, perr)
			}
			return
		}
		if want := compatflags.Filter(app.CompatFlags); !slices.Equal(got, want) {
			t.Fatalf("InBundle = %q, hostd's app lists %q (experimental: %q)", got, app.CompatFlags, want)
		}
		// The declared flags, read independently with the CLI's parser.
		var w struct {
			CompatibilityFlags []string `json:"compatibility_flags"`
		}
		std, err := hujson.Standardize([]byte(wrangler))
		if err == nil {
			err = json.Unmarshal(std, &w)
		}
		if err != nil {
			if len(got) > 0 {
				t.Logf("InBundle reads %q out of a config the CLI's hujson refuses (#922): %v", got, err)
			}
			for _, fl := range got {
				if !strings.Contains(wrangler, fl) {
					t.Fatalf("InBundle reports %q, which the config doesn't even spell: %q", fl, wrangler)
				}
			}
			return
		}
		if !slices.Equal(app.CompatFlags, w.CompatibilityFlags) {
			t.Fatalf("hostd reads compatibility_flags %q, hujson reads %q", app.CompatFlags, w.CompatibilityFlags)
		}
		for _, fl := range got {
			if !slices.Contains(w.CompatibilityFlags, fl) {
				t.Fatalf("InBundle reports %q, which the config doesn't declare (%q)", fl, w.CompatibilityFlags)
			}
		}
	})
}
