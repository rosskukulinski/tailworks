package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tw agent setup [dir] (issue #517): a directory argument is project
// scope; $HOME, a non-directory, two arguments and the removed --scope and
// --dir flags are refused before anything is planned.
func TestAgentSetupDirArg(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")
	proj := t.TempDir()
	file := filepath.Join(proj, "notadir")
	os.WriteFile(file, []byte("x"), 0o644)
	link := filepath.Join(t.TempDir(), "home-link")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		args []string
		want string // in the error's message or fix; "" = no error
	}{
		{"project", []string{"setup", proj, "--agent", "claude", "--dry-run"}, ""},
		{"remove project", []string{"remove", proj, "--dry-run"}, ""},
		{"home", []string{"setup", home, "--agent", "claude", "--dry-run"}, "with no argument"},
		{"home via symlink", []string{"setup", link, "--agent", "claude", "--dry-run"}, "with no argument"},
		{"remove home", []string{"remove", home, "--dry-run"}, "tw agent remove` with no argument"},
		{"agent id as dir", []string{"setup", "claude", "--dry-run"}, "to choose agents use --agent <id>"},
		{"file", []string{"setup", file, "--dry-run"}, "is not a directory"},
		{"two dirs", []string{"setup", proj, proj, "--dry-run"}, "at most one project directory"},
		{"--scope gone", []string{"setup", "--scope", "project", "--dry-run"}, "-scope"},
		{"--dir gone", []string{"setup", "--dir", proj, "--dry-run"}, "-dir"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := captureStdout(t, func() error { return cmdAgent(tc.args) })
			if tc.want == "" {
				if err != nil || !strings.Contains(out, "scope project") {
					t.Fatalf("tw agent %s: %v\n%s", strings.Join(tc.args, " "), err, out)
				}
				return
			}
			ce := asCLIErr(err)
			if ce == nil || ce.Code != "bad_request" {
				t.Fatalf("tw agent %s: want bad_request, got %v", strings.Join(tc.args, " "), err)
			}
			if all := ce.Message + "\n" + strings.Join(ce.Fix, "\n") + "\n" + strings.Join(ce.Lines, "\n"); !strings.Contains(all, tc.want) {
				t.Fatalf("tw agent %s: %q lacks %q", strings.Join(tc.args, " "), all, tc.want)
			}
		})
	}
	if b, _ := os.ReadDir(home); len(b) != 0 {
		t.Fatalf("wrote into home: %v", b)
	}
}
