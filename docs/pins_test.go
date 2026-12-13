package docs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/version"
)

// TestDocsWorkerdPin checks that every workerd version in docs/*.md and the
// README is the pinned one (internal/version.WorkerdPin), so a pin bump
// can't leave the docs behind (issue #869). A version followed by "and
// later" or "or later" is a minimum (when a feature arrived), not the pin:
// it only has to be no newer than the pin. Where a page doesn't need the
// number, point at `tw version` or the changelog instead of repeating it.
func TestDocsWorkerdPin(t *testing.T) {
	files, err := filepath.Glob("*.md")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, filepath.Join("..", "README.md"))
	seen := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			for _, m := range pinsWorkerdRE.FindAllStringSubmatchIndex(line, -1) {
				seen++
				v := line[m[2]:m[3]]
				if v == version.WorkerdPin {
					continue
				}
				if pinsMinimumRE.MatchString(line[m[1]:]) {
					if pinsWorkerdNewer(v, version.WorkerdPin) {
						t.Errorf("%s:%d: workerd %s or later is newer than the pin %s", f, i+1, v, version.WorkerdPin)
					}
					continue
				}
				t.Errorf("%s:%d: says workerd %s, but the pin is %s (internal/version/workerd.go): update it, or point at `tw version` instead of repeating the number",
					f, i+1, v, version.WorkerdPin)
			}
		}
	}
	if seen == 0 {
		t.Error("found no workerd version in the docs; is the pattern still right?")
	}
}

var (
	// 1.YYYYMMDD.N, workerd's npm version scheme.
	pinsWorkerdRE = regexp.MustCompile(`(?:^|[^\w.])(1\.20\d{6}\.\d+)\.?(?:[^\w.]|$)`)
	// What follows a minimum version.
	pinsMinimumRE = regexp.MustCompile(`^\W{0,3}(?:and|or) later`)
)

// pinsWorkerdNewer reports whether workerd version a is newer than b. Both
// are 1.YYYYMMDD.N.
func pinsWorkerdNewer(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	if pa[1] != pb[1] {
		return pa[1] > pb[1] // fixed-width dates compare as strings
	}
	return len(pa[2]) > len(pb[2]) || (len(pa[2]) == len(pb[2]) && pa[2] > pb[2])
}

// TestCompatPinnedVersions checks every row of COMPAT.md's "Pinned
// versions" table against the root package.json, exactly (issue #869). A
// row may name several packages ("`@ai-sdk/provider` / `provider-utils`");
// a name without a scope takes the first name's scope, and the version cell
// has either one version for all of them or one per name, in order.
func TestCompatPinnedVersions(t *testing.T) {
	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	b, err := os.ReadFile(filepath.Join("..", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &pkg); err != nil {
		t.Fatal(err)
	}
	pinned := func(name string) (string, bool) {
		if v, ok := pkg.DevDependencies[name]; ok {
			return v, true
		}
		v, ok := pkg.Dependencies[name]
		return v, ok
	}

	b, err = os.ReadFile("COMPAT.md")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	start := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "Pinned versions (root `package.json`") {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatal("COMPAT.md has no \"Pinned versions (root `package.json`, exact)\" table")
	}
	rows, checked := 0, 0
	for i := start + 1; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if l == "" && rows == 0 {
			continue
		}
		if !strings.HasPrefix(l, "|") {
			break
		}
		rows++
		cells := strings.Split(strings.Trim(l, "|"), "|")
		if rows <= 2 || len(cells) < 2 { // the header and the |---| line
			continue
		}
		names := pinsRowNames(cells[0])
		vers := strings.Split(strings.TrimSpace(cells[1]), " / ")
		if len(names) == 0 || (len(vers) != 1 && len(vers) != len(names)) {
			t.Errorf("COMPAT.md:%d: can't read the row's packages and versions: %q", i+1, l)
			continue
		}
		for j, name := range names {
			want := strings.TrimSpace(vers[0])
			if len(vers) > 1 {
				want = strings.TrimSpace(vers[j])
			}
			got, ok := pinned(name)
			switch {
			case !ok:
				t.Errorf("COMPAT.md:%d: %s isn't in package.json; drop the row or fix the name", i+1, name)
			case got != want:
				t.Errorf("COMPAT.md:%d: %s is %s in package.json, not %s", i+1, name, got, want)
			}
			checked++
		}
	}
	if checked < 10 {
		t.Errorf("checked only %d packages in COMPAT.md's pinned-versions table; is the table still where this test looks?", checked)
	}
}

var pinsCodeRE = regexp.MustCompile("`([^`]+)`")

// pinsRowNames reads the package names out of a pinned-versions row's first
// cell: the backticked names, or the first word when nothing is backticked
// ("workerd"). An unscoped name after a scoped one takes its scope.
func pinsRowNames(cell string) []string {
	var names []string
	for _, m := range pinsCodeRE.FindAllStringSubmatch(cell, -1) {
		names = append(names, m[1])
	}
	if len(names) == 0 {
		if f := strings.Fields(cell); len(f) > 0 {
			names = append(names, f[0])
		}
		return names
	}
	if scope, _, ok := strings.Cut(names[0], "/"); ok && strings.HasPrefix(scope, "@") {
		for i := 1; i < len(names); i++ {
			if !strings.HasPrefix(names[i], "@") {
				names[i] = scope + "/" + names[i]
			}
		}
	}
	return names
}
