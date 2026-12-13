package docs

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// errorCodeSources are where tailworks answers typed errors, by the
// literal codes there: a glob (test files skipped), the patterns whose
// first group is a code (only inside within's first group, when set), and
// the fewest distinct codes the glob must yield, so a pattern gone stale
// fails instead of finding nothing. Codes built at run time are not
// matched. tw's own fail("<code>", …) codes are cmd/tw's
// TestDocRefCheckErrorCodes.
var errorCodeSources = []struct {
	name, glob string
	within     *regexp.Regexp
	res        []*regexp.Regexp
	min        int
}{
	// errf(<status>, "<code>", …); mgmt/errorcodes_test.go checks that
	// each is in ErrorCode too.
	{"mgmt", "../mgmt/*.go", nil, []*regexp.Regexp{
		regexp.MustCompile(`\berrf\(\s*[^,"]+,\s*"([a-z0-9_]+)"`),
	}, 90},
	// &apiError{Code: "<code>"}, ctrError("<code>", …) and the logs and R2
	// handlers' writers.
	{"hostd", "../hostd/*.go", nil, []*regexp.Regexp{
		regexp.MustCompile(`\bapiError\{Code:\s*"([a-z0-9_]+)"`),
		regexp.MustCompile(`\bctrError\(\s*"([a-z0-9_]+)"`),
		regexp.MustCompile(`\bwrite(?:Logs|R2)Error\(\s*\w+,\s*\d+,\s*"([a-z0-9_]+)"`),
	}, 40},
	// The Code… constants (errors.go), the data plane's codes.
	{"netd", "../netd/*.go", nil, []*regexp.Regexp{
		regexp.MustCompile(`(?m)^\s*Code\w*\s*=\s*"([a-z0-9_]+)"`),
	}, 15},
	// The codes the SDK's TailnetError carries.
	{"the SDK", "../js/packages/tailnet/src/errors.ts", regexp.MustCompile(`(?s)export type TailnetErrorCode =(.*?);`), []*regexp.Regexp{
		regexp.MustCompile(`"([a-z0-9_]+)"`),
	}, 35},
}

// errorCatalogHeading is a code's entry in errors.md.
var errorCatalogHeading = regexp.MustCompile(`(?m)^### ([a-z0-9_]+)\n`)

// TestErrorCodesHaveCatalogEntries: every code mgmt (the /v1 ErrorCode
// enum and its literal errf codes), hostd, netd or the SDK answers has an
// errors.md entry, where each error's doc_url and tw's error link point,
// and every entry says When and Fix. Here, not in the packages that answer
// them, so make test-docs runs it: a docs-only branch can't drop an entry
// (#1095).
func TestErrorCodesHaveCatalogEntries(t *testing.T) {
	md, ok := Read("errors.md")
	if !ok {
		t.Fatal("docs/errors.md is not embedded")
	}
	entries := map[string]string{} // code → its entry's text
	locs := errorCatalogHeading.FindAllStringSubmatchIndex(md, -1)
	for i, l := range locs {
		end := len(md)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		entries[md[l[2]:l[3]]] = md[l[1]:end]
	}
	if len(entries) < 200 {
		t.Fatalf("found only %d `### <code>` entries in errors.md: is the pattern stale?", len(entries))
	}
	for _, c := range slices.Sorted(maps.Keys(entries)) {
		if e := entries[c]; !strings.Contains(e, "**When:**") || !strings.Contains(e, "**Fix:**") {
			t.Errorf("errors.md: the %s entry needs a **When:** and a **Fix:**", c)
		}
	}

	who := map[string][]string{} // code → who answers it
	add := func(code, by string) {
		if !slices.Contains(who[code], by) {
			who[code] = append(who[code], by)
		}
	}
	for _, c := range specErrorCodes(t) {
		add(c, "mgmt (the /v1 ErrorCode enum)")
	}
	for _, s := range errorCodeSources {
		files, err := filepath.Glob(s.glob)
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: no files match %s (%v)", s.name, s.glob, err)
		}
		found := map[string]bool{}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			src := string(b)
			if s.within != nil {
				m := s.within.FindStringSubmatch(src)
				if m == nil {
					t.Fatalf("%s: %s has no match for %s", s.name, f, s.within)
				}
				src = m[1]
			}
			for _, re := range s.res {
				for _, m := range re.FindAllStringSubmatch(src, -1) {
					found[m[1]] = true
					add(m[1], s.name+" ("+strings.TrimPrefix(f, "../")+")")
				}
			}
		}
		if len(found) < s.min {
			t.Fatalf("found only %d codes for %s in %s: is the pattern stale?", len(found), s.name, s.glob)
		}
	}
	for _, c := range slices.Sorted(maps.Keys(who)) {
		if _, ok := entries[c]; !ok {
			t.Errorf("errors.md has no `### %s` entry (When/Fix, in sorted position); answered by %s", c, strings.Join(who[c], ", "))
		}
	}
}

// specErrorCodes is the ErrorCode enum of api/openapi.yaml.
func specErrorCodes(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Components struct {
			Schemas struct {
				ErrorCode struct {
					Enum []string `yaml:"enum"`
				} `yaml:"ErrorCode"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(b, &spec); err != nil {
		t.Fatal(err)
	}
	codes := spec.Components.Schemas.ErrorCode.Enum
	if len(codes) < 100 {
		t.Fatalf("api/openapi.yaml: found only %d ErrorCode values", len(codes))
	}
	return codes
}
