package gen_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/gen"
)

// TestPythonBaselineConfig (ADR-058): tenant-py runs with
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

// TestPythonDedicatedConfig (#768, ADR-058 amendment): an app whose date
// or flags select dedicated snapshots can run tenant-py with its own flags
// (Options.PyDedicated); the producer's config (SnapshotRun) has no
// listening socket; and PyDigest, what a dedicated snapshot is bound to,
// is the same for the producer's and the serving config on either tier,
// and changes with the code, a var or a secret.
func TestPythonDedicatedConfig(t *testing.T) {
	app, err := bundle.Parse(pythonFiles())
	if err != nil {
		t.Fatal(err)
	}
	if !gen.PythonWantsDedicated(app) { // 2026-04-01
		t.Fatal("a 2026 Python app doesn't select dedicated snapshots")
	}
	old := *app
	old.CompatDate = "2025-06-01"
	optOut := *app
	optOut.CompatFlags = append([]string{"disable_python_dedicated_snapshot"}, app.CompatFlags...)
	flagged := old
	flagged.CompatFlags = append([]string{"python_dedicated_snapshot"}, app.CompatFlags...)
	if gen.PythonWantsDedicated(&old) || gen.PythonWantsDedicated(&optOut) || !gen.PythonWantsDedicated(&flagged) {
		t.Fatal("PythonWantsDedicated: date, opt-out or flag ignored")
	}

	gen1 := func(a *bundle.App, mod func(*gen.Options)) (string, string) {
		t.Helper()
		dir := t.TempDir()
		o := gen.Options{Dir: dir + "/i", DOStorage: dir + "/do", DeploymentID: "d1", Workload: a.Name, PyDedicated: true}
		if mod != nil {
			mod(&o)
		}
		res, err := gen.Generate(a, o)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(res.Config)
		return string(b), res.PyDigest
	}
	serve, d := gen1(app, nil)
	py := serve[strings.Index(serve, "const tenantPy :"):]
	if f := py[:strings.Index(py, "modules")]; strings.Contains(f, "disable_python_dedicated_snapshot") {
		t.Errorf("dedicated mode still turns dedicated snapshots off: %s", f)
	}
	prod, dp := gen1(app, func(o *gen.Options) { o.SnapshotRun = true })
	if strings.Contains(prod, "sockets = [") || !strings.Contains(serve, "sockets = [") {
		t.Error("the producer's config listens, or the serving one doesn't")
	}
	_, dv := gen1(app, func(o *gen.Options) {
		o.Guest = &gen.GuestNet{Ingress: "*:8080", EgressObj: "192.168.72.1:3128", EgressWL: "192.168.72.1:3129", HostAPI: "192.168.72.1:3130", DOStorage: "/run/tailworks/do"}
	})
	_, dl := gen1(app, func(o *gen.Options) {
		o.Loopback = &gen.LoopbackNet{EgressObj: "127.0.0.1:1", EgressWL: "127.0.0.1:2", HostAPI: "127.0.0.1:3", Token: "t"}
	})
	if d == "" || dp != d || dv != d || dl != d {
		t.Fatalf("PyDigest differs across serving (%s), producer (%s), microVM (%s) and Landlock (%s) configs", d, dp, dv, dl)
	}
	for name, change := range map[string]func(a *bundle.App){
		"code":   func(a *bundle.App) { a.Modules["src/helper.py"] = []byte("def double(x):\n    return x + x\n") },
		"var":    func(a *bundle.App) { a.Vars = map[string]json.RawMessage{"GREETING": json.RawMessage(`"yo"`)} },
		"secret": func(a *bundle.App) { a.Secrets = map[string]string{"TOKEN": "s2"} },
	} {
		b, _ := bundle.Parse(pythonFiles())
		change(b)
		if _, d2 := gen1(b, nil); d2 == d {
			t.Errorf("PyDigest unchanged by a different %s", name)
		}
	}
}
