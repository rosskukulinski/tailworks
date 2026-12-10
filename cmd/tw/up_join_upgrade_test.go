package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// joinUpgradeFixture lays out bin/tw-hostd under dir, as install.sh
// (VERSION, share/tailworks), npm (package.json) or neither.
func joinUpgradeFixture(t *testing.T, kind string) (dir, bin string) {
	t.Helper()
	dir = t.TempDir()
	bin = filepath.Join(dir, "bin", "tw-hostd")
	mk := func(p, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mk(bin, "#!/bin/sh\n")
	switch kind {
	case "prefix":
		mk(filepath.Join(dir, "VERSION"), "0.0.1\n")
		mk(filepath.Join(dir, "share", "tailworks", "release.json"), "{}\n")
	case "npm":
		mk(filepath.Join(dir, "VERSION"), "0.0.1\n")
		mk(filepath.Join(dir, "share", "tailworks", "release.json"), "{}\n")
		mk(filepath.Join(dir, "package.json"), `{"name": "@tailworks/cli-linux-arm64", "version": "0.0.1"}`)
	}
	return dir, bin
}

// TestJoinUpgradeOf (#751): a joined host self-upgrades only from an
// install.sh prefix; npm owns its binaries, and a dev build has nothing
// to upgrade.
func TestJoinUpgradeOf(t *testing.T) {
	joined := Config{Mode: ModeJoined}
	for _, c := range []struct {
		kind string
		self bool
		why  string
	}{
		{"prefix", true, ""},
		{"npm", false, "an npm install (@tailworks/cli-linux-arm64)"},
		{"dev", false, "doesn't run from an install.sh prefix"},
	} {
		t.Run(c.kind, func(t *testing.T) {
			dir, bin := joinUpgradeFixture(t, c.kind)
			ju := joinUpgradeOf(bin)
			if ju.Self != c.self || !strings.Contains(ju.Why, c.why) {
				t.Fatalf("joinUpgradeOf: %+v", ju)
			}
			if c.self && !samePath(ju.Prefix, dir) {
				t.Fatalf("prefix %q, want %q", ju.Prefix, dir)
			}
			args := joinedHostdArgs(joined, bin)
			if got := slices.Contains(args, "-self-upgrade"); got != c.self {
				t.Fatalf("joined host's tw-hostd args %v", args)
			}
			hook := joinedOnHostdExit(joined, bin, t.Logf, make(chan struct{}))
			if (hook != nil) != c.self {
				t.Fatalf("exit hook set = %v, want %v", hook != nil, c.self)
			}
			line := joinUpgradeLine(ju)
			if c.self != strings.HasPrefix(line, "fleet upgrade runs install releases here") ||
				!c.self && !strings.Contains(line, "operator step") {
				t.Fatalf("status line: %s", line)
			}
		})
	}
}

// TestJoinUpgradeOnlyJoined: a control plane's own tw-hostd child (two
// processes) is unchanged, even from an install.sh prefix.
func TestJoinUpgradeOnlyJoined(t *testing.T) {
	_, bin := joinUpgradeFixture(t, "prefix")
	if args := joinedHostdArgs(Config{}, bin); args != nil {
		t.Fatalf("control plane: %v", args)
	}
	if joinedOnHostdExit(Config{}, bin, t.Logf, make(chan struct{})) != nil {
		t.Fatal("control plane: exit hook set")
	}
}

// TestJoinedOnHostdExitIgnores: only status 75 re-executes, and not once
// the supervisor is stopping (the hook returns, so the supervisor carries
// on; a re-exec would replace this test binary).
func TestJoinedOnHostdExitIgnores(t *testing.T) {
	_, bin := joinUpgradeFixture(t, "prefix")
	joined := Config{Mode: ModeJoined}
	run := make(chan struct{})
	for _, code := range []int{0, 1, -1, 74} {
		joinedOnHostdExit(joined, bin, t.Logf, run)(code)
	}
	stopped := make(chan struct{})
	close(stopped)
	joinedOnHostdExit(joined, bin, t.Logf, stopped)(hostdExitRestart)
}
