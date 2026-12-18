package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// appWorkloadCmds are the data commands that take the workload from the
// app in the current directory (issue #524).
var appWorkloadCmds = []struct {
	name string
	run  func() error
}{
	{"d1 ls", func() error { return cmdD1([]string{"ls"}) }},
	{"kv namespace ls", func() error { return cmdKV([]string{"namespace", "ls"}) }},
	{"kv key ls", func() error { return cmdKV([]string{"key", "ls", "--namespace", "NS"}) }},
	{"r2 bucket ls", func() error { return cmdR2([]string{"bucket", "ls"}) }},
	{"secret ls", func() error { return cmdSecret([]string{"ls"}) }},
}

// An app that fails to load reports loadApp's own error, not "no app".
func TestAppWorkloadSurfacesLoadError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tailworks.jsonc"), []byte(`{"name": "notes", "objcts": {}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "wrangler.jsonc"), []byte(`{"name": "notes", "main": "src/index.ts"}`), 0o644)
	t.Chdir(dir)
	for _, c := range appWorkloadCmds {
		err := c.run()
		txt := cliText(err)
		if cliCode(err) != "bad_request" || !strings.Contains(txt, "objcts") || strings.Contains(txt, "no app in the current directory") {
			t.Errorf("%s: %v\n%s", c.name, err, txt)
		}
		if !strings.Contains(txt, "tw "+c.name+" … --workload <workload>") || !strings.Contains(txt, "to skip the app in this directory") {
			t.Errorf("%s: no --workload fix:\n%s", c.name, txt)
		}
	}
}

// With no app config at all, the error stays "no app in the current directory".
func TestAppWorkloadNoApp(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, c := range appWorkloadCmds {
		err := c.run()
		txt := cliText(err)
		if cliCode(err) != "bad_request" || !strings.Contains(txt, "no app in the current directory") || !strings.Contains(txt, "--workload <workload>") {
			t.Errorf("%s: %v\n%s", c.name, err, txt)
		}
	}
}

func TestAppBaseName(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ tw, wr, want string }{
		{"a", "b", "a"},
		{"", "b", "b"},
		{"", "", "dir"},
	} {
		if got := appBaseName(c.tw, c.wr, "/x/dir"); got != c.want {
			t.Errorf("appBaseName(%q, %q) = %q, want %q", c.tw, c.wr, got, c.want)
		}
	}
}

// writeNamedApp is a wrangler-only app whose wrangler.jsonc "name" is name.
func writeNamedApp(t *testing.T, name string) string {
	t.Helper()
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "src"), 0o755)
	os.WriteFile(filepath.Join(d, "wrangler.jsonc"), []byte(`{"name": "`+name+`", "main": "src/index.js", "compatibility_date": "2026-04-01"}`), 0o644)
	os.WriteFile(filepath.Join(d, "src", "index.js"), []byte(`export default { fetch() { return new Response("ok"); } };`), 0o644)
	return d
}

// An app whose wrangler "name" is not a valid workload name (issue #1129)
// fails in loadApp, with the field, the rule and a fix, before tw builds or
// uploads anything.
func TestAppWorkloadNameInvalid(t *testing.T) {
	for _, name := range []string{"MyWorker", "a_b", "-lead", strings.Repeat("a", 42)} {
		_, err := loadApp(writeNamedApp(t, name), "")
		txt := cliText(err)
		if cliCode(err) != "bad_request" || !strings.Contains(txt, `wrangler.jsonc "name"`) || !strings.Contains(txt, "at most 41 characters") ||
			!strings.Contains(txt, "rename it in wrangler.jsonc") || !strings.Contains(txt, "--workload") {
			t.Errorf("%q: %v\n%s", name, err, txt)
		}
	}
	// 41 characters is hostd's limit, and fine.
	if _, err := loadApp(writeNamedApp(t, strings.Repeat("a", 41)), ""); err != nil {
		t.Fatalf("41 characters: %v", cliText(err))
	}
	// The data commands name the field too, and add their own --workload fix.
	t.Chdir(writeNamedApp(t, "MyWorker"))
	for _, c := range appWorkloadCmds {
		txt := cliText(c.run())
		if !strings.Contains(txt, `wrangler.jsonc "name"`) || !strings.Contains(txt, "tw "+c.name+" … --workload <workload>") {
			t.Errorf("%s:\n%s", c.name, txt)
		}
	}
}

// tw deploy in an app named MyWorker fails before the upload: mgmt never
// sees a deploy (issue #1129).
func TestDeployInvalidWorkloadName(t *testing.T) {
	e := newPubEnv(t)
	out, err := e.call(t, cmdDeploy, writeNamedApp(t, "MyWorker"), "--no-wait")
	if txt := cliText(err); cliCode(err) != "bad_request" || !strings.Contains(txt, `wrangler.jsonc "name"`) || !strings.Contains(txt, "at most 41 characters") {
		t.Fatalf("%v\n%s\n%s", err, txt, out)
	}
	ds, err := e.st.ListDeployments(context.Background(), mgmt.DeploymentFilter{TenantID: e.tenantID}, mgmt.Page{})
	if err != nil || len(ds) != 0 {
		t.Fatalf("deployments after a refused deploy: %v %v", ds, err)
	}
}
