package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// templatePinLockfiles are the lockfiles the templates' pins follow, in
// order: the root one, whose versions the release vendors (scripts/release.sh
// → scripts/vendor-node-modules.mjs) and make test-sdk runs, then e2e/node's,
// the Node-tier template's third-party deps that make test-node runs (#875).
var templatePinLockfiles = []string{
	filepath.Join("..", "..", "package-lock.json"),
	filepath.Join("..", "..", "e2e", "node", "package-lock.json"),
}

// templatePinDrift lists every template dependency (dependencies and
// devDependencies) whose version isn't exactly the one the first lockfile
// that has the package resolved it to. Workspace packages (links, the
// @tailworks/* packages) and packages no lockfile has are not checked.
func templatePinDrift(templatesDir string, lockfiles []string) ([]string, error) {
	type lockPkg struct {
		Version string `json:"version"`
		Link    bool   `json:"link"`
	}
	var locks []map[string]lockPkg
	for _, f := range lockfiles {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var l struct {
			Packages map[string]lockPkg `json:"packages"`
		}
		if err := json.Unmarshal(b, &l); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		locks = append(locks, l.Packages)
	}
	ents, err := os.ReadDir(templatesDir)
	if err != nil {
		return nil, err
	}
	var drift []string
	for _, e := range ents {
		pjPath := filepath.Join(templatesDir, e.Name(), "package.json")
		b, err := os.ReadFile(pjPath)
		if os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		var pj struct {
			Dependencies    map[string]string `json:"dependencies"`
			DevDependencies map[string]string `json:"devDependencies"`
		}
		if err := json.Unmarshal(b, &pj); err != nil {
			return nil, fmt.Errorf("%s: %w", pjPath, err)
		}
		for _, deps := range []map[string]string{pj.Dependencies, pj.DevDependencies} {
			for name, want := range deps {
				for i, l := range locks {
					p, ok := l["node_modules/"+name]
					if !ok {
						continue
					}
					if !p.Link && want != p.Version {
						drift = append(drift, fmt.Sprintf("templates/%s/package.json %s %q: %s has %s", e.Name(), name, want, lockfiles[i], p.Version))
					}
					break
				}
			}
		}
	}
	slices.Sort(drift)
	return drift, nil
}

// TestTemplatePinsFollowLockfile: every template pins the exact version the
// root lockfile (or, for the Node-tier template's own deps, e2e/node's)
// resolved, so tw dev in a fresh app (the vendored root versions) and the
// same app after npm install run the same code. A Dependabot bump of the
// root fails here until the templates' package.json files carry it too.
func TestTemplatePinsFollowLockfile(t *testing.T) {
	drift, err := templatePinDrift(filepath.Join("..", "..", "js", "packages", "create-tailworks", "templates"), templatePinLockfiles)
	if err != nil {
		t.Fatal(err)
	}
	if len(drift) > 0 {
		t.Errorf("template pins differ from the lockfile; set them to the lockfile's version:\n  %s", strings.Join(drift, "\n  "))
	}
}

// TestTemplatePinDriftCatchesOlderPin: the check reports a pin older than
// the lockfile's and a range, and skips workspace links and packages no
// lockfile has.
func TestTemplatePinDriftCatchesOlderPin(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, "package-lock.json")
	os.WriteFile(lock, []byte(`{"packages": {
		"node_modules/agents": {"version": "0.35.0"},
		"node_modules/zod": {"version": "4.6.7"},
		"node_modules/@tailworks/tailnet": {"resolved": "js/packages/tailnet", "link": true}
	}}`), 0o644)
	tpl := filepath.Join(dir, "templates", "a")
	os.MkdirAll(tpl, 0o755)
	os.WriteFile(filepath.Join(tpl, "package.json"), []byte(`{
		"name": "a", "private": true,
		"dependencies": {"agents": "0.34.0", "@tailworks/tailnet": "^0.8.0", "other": "1.0.0"},
		"devDependencies": {"zod": "^4.6.7"}
	}`), 0o644)
	drift, err := templatePinDrift(filepath.Join(dir, "templates"), []string{lock})
	if err != nil {
		t.Fatal(err)
	}
	if len(drift) != 2 || !strings.Contains(drift[0], `agents "0.34.0"`) || !strings.Contains(drift[1], `zod "^4.6.7"`) {
		t.Fatalf("drift = %q, want agents and zod", drift)
	}
}
