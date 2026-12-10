package gen_test

import (
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/gen"
)

// TestPythonBaselineConfig (ADR-python-snapshots): tenant-py runs with
// dedicated snapshots off, even when the app asks for them (it would
// otherwise refuse a baseline snapshot), and the baseline producer's
// config has tenant-py's date and flags and none of the app's code.
func TestPythonBaselineConfig(t *testing.T) {
	files := pythonFiles()
	files["wrangler.jsonc"] = []byte(strings.Replace(string(files["wrangler.jsonc"]),
		`"python_workers"`, `"python_workers", "python_dedicated_snapshot"`, 1))
	app, err := bundle.Parse(files)
	if err != nil {
		t.Fatal(err)
	}
	cfg := generate(t, app)
	py := cfg[strings.Index(cfg, "const tenantPy :"):]
	flags := py[:strings.Index(py, "modules")]
	if strings.Contains(flags, `"python_dedicated_snapshot"`) || !strings.Contains(flags, `"disable_python_dedicated_snapshot"`) {
		t.Errorf("tenant-py's flags: %s", flags)
	}
	base := gen.PythonBaselineConfig(app)
	if !strings.Contains(base, flags[strings.Index(flags, "compatibilityDate"):]) {
		t.Errorf("the baseline config's date and flags differ from tenant-py's:\n%s\nvs\n%s", base, flags)
	}
	for p := range app.Modules {
		if strings.Contains(base, p[strings.LastIndex(p, "/")+1:]) && !strings.HasSuffix(p, gen.PythonBaselineMain) {
			t.Errorf("the baseline config names the app's module %s:\n%s", p, base)
		}
	}
	if !strings.Contains(base, `(name = "main.py", pythonModule = embed "main.py")`) {
		t.Errorf("baseline config:\n%s", base)
	}
	// The key: the same date and flags give the same config, another date another.
	other := *app
	other.CompatDate = "2026-09-01"
	if gen.PythonBaselineConfig(&other) == base {
		t.Error("a different compatibility date gave the same baseline config")
	}
}
