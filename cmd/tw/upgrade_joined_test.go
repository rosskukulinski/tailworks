package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// joinedUpgradeFixture is a host joined with tw up --join that tw upgrade
// runs on (issue #1098): an install.sh prefix with tw 9.0.0 installed (the
// repo's install.sh in it), the extracted release of tw 9.1.0 (unsigned:
// the runs pass --allow-unsigned) with the repo's install.sh, and the
// state dir: tw.json in mode joined, host h2, and the empty
// <state>/mgmt/mgmt.db an older tw restore could leave on a joined host
// (#1063). Each release's tw appends its arguments to log, and 9.1.0's tw
// up rewrites tw.json (another hostname prefix), as a newer release may.
// The versions are past every embedded catalog entry, so only the
// release's own catalog (with a contract migration) shows in the plan.
type joinedUpgradeFixture struct {
	prefix, rel, state, log string
}

func newJoinedUpgradeFixture(t *testing.T) joinedUpgradeFixture {
	t.Helper()
	t.Setenv("TW_ALLOW_UNSIGNED", "")
	t.Setenv("HOME", t.TempDir()) // no agent skills to refresh: the plan's steps are the upgrade's own
	root := t.TempDir()
	x := joinedUpgradeFixture{prefix: filepath.Join(root, "prefix"), rel: filepath.Join(root, "tailworks-9.1.0"),
		state: filepath.Join(root, "state"), log: filepath.Join(root, "tw.log")}
	inst, err := os.ReadFile(filepath.Join("..", "..", "scripts", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	write := func(p, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	releaseJSON := func(v string) string {
		return fmt.Sprintf(`{"version":%q,"os":%q,"arch":%q}`, v, runtime.GOOS, runtime.GOARCH)
	}
	// tw 9.0.0, installed.
	write(filepath.Join(x.prefix, "VERSION"), "9.0.0\n")
	write(filepath.Join(x.prefix, "bin", "tw"), "#!/bin/sh\necho \"9.0.0 $*\" >> '"+x.log+"'\n")
	write(filepath.Join(x.prefix, "share", "tailworks", "release.json"), releaseJSON("9.0.0"))
	write(filepath.Join(x.prefix, "install.sh"), string(inst))
	// tw 9.1.0, the release.
	rewritten := `{"v": 1, "mode": "joined", "hostID": "h2", "joinMgmtURL": "https://tw-mgmt.t.ts.net", "hostnamePrefix": "by-9.1.0-", "createdAt": "x"}`
	files := map[string]string{
		"install.sh": string(inst),
		"VERSION":    "9.1.0\n",
		"bin/tw": "#!/bin/sh\necho \"9.1.0 $*\" >> '" + x.log + "'\n" +
			"if [ \"$1\" = up ]; then echo '" + rewritten + "' > '" + filepath.Join(x.state, "tw.json") + "'; fi\n",
		"bin/workerd":                  "#!/bin/sh\necho workerd\n", // install.sh runs it before it swaps
		"share/tailworks/release.json": releaseJSON("9.1.0"),
		"share/tailworks/catalog.json": `[{"version": "9.1.0", "date": "2099-01-01", "contractMigrations": ["0099_drop_legacy"], "notes": []}]`,
	}
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var sums strings.Builder
	for _, n := range names {
		write(filepath.Join(x.rel, n), files[n])
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256([]byte(files[n])), n)
	}
	write(filepath.Join(x.rel, "SHA256SUMS"), sums.String())
	// The joined host's state dir.
	s := &state{Dir: x.state, Cfg: Config{Mode: ModeJoined, HostID: "h2", JoinMgmtURL: "https://tw-mgmt.t.ts.net", CreatedAt: "x"}}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(x.state, "mgmt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(x.state, "mgmt", "mgmt.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return x
}

// run is tw upgrade --json on the fixture, with a short health check (the
// bound is the behaviour under test: nothing answers). res is the zero
// value when tw upgrade printed none (it fails before the result).
func (x joinedUpgradeFixture) run(t *testing.T, more ...string) (res localResult, err error) {
	t.Helper()
	t.Cleanup(func() { jsonOut = false })
	args := append([]string{"--state-dir", x.state, "--prefix", x.prefix, "--from", x.rel, "--allow-unsigned", "--health-timeout", "1s", "--json"}, more...)
	stdout, err := captureStdout(t, func() error { return cmdUpgrade(args) })
	if strings.TrimSpace(stdout) != "" {
		if jerr := json.Unmarshal([]byte(stdout), &res); jerr != nil {
			t.Fatalf("tw upgrade %s: %v (%v)\n%s", strings.Join(args, " "), jerr, err, stdout)
		}
	}
	return res, err
}

// leftoverUntouched fails unless <state>/mgmt holds only the empty
// mgmt.db the fixture put there: nothing opened (a -wal), restored or
// fenced it.
func (x joinedUpgradeFixture) leftoverUntouched(t *testing.T, when string) {
	t.Helper()
	ents, _ := os.ReadDir(filepath.Join(x.state, "mgmt"))
	if len(ents) != 1 || ents[0].Name() != "mgmt.db" {
		t.Fatalf("%s: <state>/mgmt holds %v, want the leftover mgmt.db alone", when, ents)
	}
	if fi, err := os.Stat(filepath.Join(x.state, "mgmt", "mgmt.db")); err != nil || fi.Size() != 0 {
		t.Fatalf("%s: the leftover mgmt.db: %v %v (want it untouched, 0 bytes)", when, fi, err)
	}
}

// tailOfLog is the last tw the fixture ran, with its arguments.
func (x joinedUpgradeFixture) tailOfLog(t *testing.T) string {
	t.Helper()
	b, _ := os.ReadFile(x.log)
	ls := strings.Split(strings.TrimSpace(string(b)), "\n")
	return ls[len(ls)-1]
}

// onlyTwJSON fails unless the backup in dir holds tw.json alone: no
// mgmt/, no store.
func onlyTwJSON(t *testing.T, dir string) {
	t.Helper()
	if ents, _ := os.ReadDir(dir); len(ents) != 1 || ents[0].Name() != "tw.json" {
		t.Fatalf("the backup %s holds %v, want tw.json alone", dir, ents)
	}
}

// standInSupervisor writes the pid of a live process to dir's
// supervisor.pid, so tw upgrade and tw upgrade rollback see tailworks
// running there and health-check the restart. Its argv0 is tw-supervisor:
// on Linux pidAlive counts only a tailworks binary, by
// /proc/<pid>/cmdline. Right after Start returns, that can still be empty
// or the parent's (the child's exec hasn't set up its argv yet; on a busy
// machine, a few starts in a hundred), so it waits until the process
// counts as running. Nothing answers on the host agent's socket, so the
// health check fails.
func standInSupervisor(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("sleep", "600")
	cmd.Args[0] = "tw-supervisor"
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	pid := cmd.Process.Pid
	if err := os.WriteFile(filepath.Join(dir, "supervisor.pid"), []byte(strconv.Itoa(pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	// Generous: the exec takes microseconds, but a loaded runner may not
	// schedule it for a while.
	for deadline := time.Now().Add(30 * time.Second); !(&state{Dir: dir}).supervisorAlive(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			cmdline, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
			t.Fatalf("the stand-in supervisor (pid %d, /proc cmdline %q) doesn't count as running after 30s", pid, cmdline)
		}
	}
}

// TestUpgradeJoinedHostPlan is tw upgrade --plan on a joined host (issue
// #1098), stopped and running, text and --json: the steps back up tw.json
// and put it back on a rollback, with no line about a store (no
// <state>/mgmt, no custody), and the release's contract migration isn't
// listed (it runs in mgmt's store, on the mgmt machine). The same release
// on a control plane lists both.
func TestUpgradeJoinedHostPlan(t *testing.T) {
	x := newJoinedUpgradeFixture(t)
	steps := regexp.MustCompile(`(?m)^  \d\. .*$`)
	plan := func(dir string) (localPlan, []string, string) {
		t.Helper()
		t.Cleanup(func() { jsonOut = false })
		args := []string{"--state-dir", dir, "--prefix", x.prefix, "--from", x.rel, "--allow-unsigned", "--plan"}
		text, err := captureStdout(t, func() error { return cmdUpgrade(args) })
		if err != nil {
			t.Fatalf("tw upgrade --plan: %v", err)
		}
		js, err := captureStdout(t, func() error { return cmdUpgrade(append(slices.Clone(args), "--json")) })
		var res localResult
		if err != nil || json.Unmarshal([]byte(js), &res) != nil {
			t.Fatalf("tw upgrade --plan --json: %v\n%s", err, js)
		}
		return res.Plan, steps.FindAllString(text, -1), text
	}
	joined := func(what string, p localPlan, lines []string, text string, n int) {
		t.Helper()
		if len(p.Steps) != n || len(lines) != n {
			t.Fatalf("%s: steps %q, text:\n%s", what, p.Steps, text)
		}
		for _, st := range append(slices.Clone(p.Steps), lines...) {
			if strings.Contains(st, "store") || strings.Contains(st, "custody") || strings.Contains(st, filepath.Join(x.state, "mgmt")) {
				t.Fatalf("%s: a step about a store on a joined host: %q", what, st)
			}
		}
		if !strings.HasPrefix(p.Steps[0], "back up "+filepath.Join(x.state, "tw.json")+" into ") {
			t.Fatalf("%s: the backup step: %q", what, p.Steps[0])
		}
		if len(p.ContractMigrations) != 0 || strings.Contains(text, "contract migrations") {
			t.Fatalf("%s: contract migrations on a joined host: %q\n%s", what, p.ContractMigrations, text)
		}
	}
	p, lines, text := plan(x.state)
	joined("stopped", p, lines, text, 4)
	if !strings.Contains(p.Steps[3], "install only") {
		t.Fatalf("stopped: steps %q", p.Steps)
	}
	standInSupervisor(t, x.state)
	p, lines, text = plan(x.state)
	joined("running", p, lines, text, 5)
	if !strings.Contains(p.Steps[3], "until the host agent answers") || !strings.Contains(p.Steps[4], "roll back to 9.0.0 and put that tw.json back") {
		t.Fatalf("running: steps %q", p.Steps)
	}
	x.leftoverUntouched(t, "after --plan")
	if _, err := os.Stat(filepath.Join(x.state, "backups")); err == nil {
		t.Fatal("--plan took a backup")
	}

	// A control plane, with the same release: the store and the migration.
	cp := &state{Dir: t.TempDir(), Cfg: Config{Tailnet: "t.ts.net", HostID: "h1", CreatedAt: "x"}}
	if err := cp.save(); err != nil {
		t.Fatal(err)
	}
	p, _, _ = plan(cp.Dir)
	if !strings.Contains(p.Steps[0], filepath.Join(cp.Dir, "mgmt")+" (store + custody)") || !slices.Equal(p.ContractMigrations, []string{"0099_drop_legacy"}) {
		t.Fatalf("a control plane's plan: %+v", p)
	}
}

// TestUpgradeJoinedHostAutoRollback is tw upgrade's automatic rollback on
// a joined host (issue #1098) with the empty <state>/mgmt/mgmt.db an older
// tw restore left there (#1063). 9.1.0 doesn't become healthy; the
// rollback puts 9.0.0 and the tw.json from before the upgrade back, runs
// no restore fence and starts 9.0.0 again. Nothing opens, copies, restores
// or fences that mgmt.db: the backup holds tw.json alone, and the file is
// left as it was (0 bytes, no -wal). Before the fix the backup copied it,
// the rollback restored it and failed at the fence ("no such table:
// leases"), with tailworks left stopped. The hint names the host agent's
// log.
func TestUpgradeJoinedHostAutoRollback(t *testing.T) {
	x := newJoinedUpgradeFixture(t)
	standInSupervisor(t, x.state)
	res, err := x.run(t, "--yes")
	text := cliText(err)
	if cliCode(err) != "upgrade_failed" || !strings.Contains(text, "rolled back to 9.0.0, tw.json restored from "+res.Backup) || strings.Contains(text, "rollback failed") {
		t.Fatalf("tw upgrade on a joined host that doesn't become healthy: %v\n%s", err, text)
	}
	if !strings.Contains(text, "tw logs --component hostd   (why the new release failed)") || strings.Contains(text, "--component mgmt") {
		t.Fatalf("the hint on a joined host:\n%s", text)
	}
	if !res.RolledBack || res.Upgraded || filepath.Dir(res.Backup) != filepath.Join(x.state, "backups") {
		t.Fatalf("the result: %+v", res)
	}
	if v, pv := upgradeRollbackRead(filepath.Join(x.prefix, "VERSION")), upgradeRollbackRead(filepath.Join(x.prefix, "VERSION.prev")); v != "9.0.0" || pv != "9.1.0" {
		t.Fatalf("after the rollback VERSION %s, VERSION.prev %s", v, pv)
	}
	onlyTwJSON(t, res.Backup)
	x.leftoverUntouched(t, "after the rollback")
	// tw.json is the one from before (9.1.0's tw up rewrote it), and 9.0.0
	// was started again.
	if s, err := openState(x.state); err != nil || !s.Cfg.joined() || s.Cfg.HostID != "h2" || s.Cfg.HostnamePrefix != "" {
		t.Fatalf("tw.json after the rollback: %+v %v (want the backup's)", s, err)
	}
	if last := x.tailOfLog(t); last != "9.0.0 up --yes --state-dir "+x.state {
		t.Fatalf("the last tw run: %q, want 9.0.0's tw up", last)
	}
}

// TestUpgradeJoinedHostNoRollback is tw upgrade --no-rollback on a joined
// host whose new release isn't healthy (issue #1098): 9.1.0 stays, the
// leftover mgmt.db isn't opened to look for a contract migration, and the
// hints name the host agent's log and tw upgrade rollback with the backup,
// which puts tw.json back. Following it, tw upgrade rollback's own health
// check fails too: its hint names the host agent's log as well.
func TestUpgradeJoinedHostNoRollback(t *testing.T) {
	x := newJoinedUpgradeFixture(t)
	standInSupervisor(t, x.state)
	_, err := x.run(t, "--yes", "--no-rollback")
	text := cliText(err)
	if cliCode(err) != "upgrade_failed" || !strings.Contains(text, "not rolled back: --no-rollback") ||
		!strings.Contains(text, "tw logs --component hostd   and   tw doctor") || strings.Contains(text, "--component mgmt") ||
		!strings.Contains(text, "(puts tw 9.0.0 and the tw.json from before the upgrade back)") {
		t.Fatalf("tw upgrade --no-rollback on a joined host:\n%s", text)
	}
	if v := upgradeRollbackRead(filepath.Join(x.prefix, "VERSION")); v != "9.1.0" {
		t.Fatalf("after --no-rollback VERSION %s", v)
	}
	x.leftoverUntouched(t, "after --no-rollback")
	backups, _ := filepath.Glob(filepath.Join(x.state, "backups", "*-9.0.0"))
	if len(backups) != 1 || !strings.Contains(text, "tw upgrade rollback "+backups[0]+" --yes") {
		t.Fatalf("backups %v, hint:\n%s", backups, text)
	}
	onlyTwJSON(t, backups[0])

	// The hint's command. The previous release doesn't become healthy
	// either (nothing answers): the hint names the host agent's log.
	defer func(d time.Duration) { upgradeRollbackHealthTimeout = d }(upgradeRollbackHealthTimeout)
	upgradeRollbackHealthTimeout = time.Second
	_, err = captureStdout(t, func() error {
		return cmdUpgradeRollback([]string{"--prefix", x.prefix, "--state-dir", x.state, backups[0], "--yes", "--json"})
	})
	text = cliText(err)
	if cliCode(err) != "upgrade_failed" || !strings.Contains(text, "rolled back to tw 9.0.0, but it did not become healthy") ||
		!strings.Contains(text, "tw logs --component hostd   and   tw doctor") || strings.Contains(text, "--component mgmt") {
		t.Fatalf("tw upgrade rollback on a joined host that doesn't become healthy:\n%s", text)
	}
	if v := upgradeRollbackRead(filepath.Join(x.prefix, "VERSION")); v != "9.0.0" {
		t.Fatalf("after tw upgrade rollback VERSION %s", v)
	}
	if s, err := openState(x.state); err != nil || s.Cfg.HostnamePrefix != "" {
		t.Fatalf("tw.json after tw upgrade rollback: %+v %v (want the backup's)", s, err)
	}
	x.leftoverUntouched(t, "after tw upgrade rollback")
}

// TestUpgradeRollbackJoinedDidntStart: tw upgrade rollback on a running
// joined host whose previous release doesn't start. The hint names the
// host agent's log (issue #1098), as every hint does there; a control
// plane's names mgmt's, and a joined host's half-done rollback has no
// tw restore of a store to suggest.
func TestUpgradeRollbackJoinedDidntStart(t *testing.T) {
	prefix, s, _ := upgradeRollbackJoinedFixture(t)
	standInSupervisor(t, s.Dir)
	if err := os.WriteFile(filepath.Join(prefix, "bin.prev", "tw"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := cmdUpgradeRollback([]string{"--prefix", prefix, "--state-dir", s.Dir, "--yes", "--json"})
	t.Cleanup(func() { jsonOut = false })
	text := cliText(err)
	if cliCode(err) != "upgrade_failed" || !strings.Contains(text, "rolled back to tw 0.4.0, but it didn't start") ||
		!strings.Contains(text, "tw logs --component hostd   and   tw doctor") || strings.Contains(text, "--component mgmt") {
		t.Fatalf("tw upgrade rollback on a joined host whose previous release doesn't start:\n%s", text)
	}
	cp := &state{Cfg: Config{Tailnet: "t.ts.net"}}
	if h := upgradeLogsHint(cp); h != "tw logs --component mgmt" {
		t.Fatalf("a control plane's hint: %q", h)
	}
	if h := upgradeHalfRolledBack(s, "0.4.0", "/b"); strings.Contains(h, "tw restore") || strings.Contains(h, "store didn't") || !strings.Contains(h, "tw logs --component hostd") {
		t.Fatalf("a joined host's hint after a half-done rollback: %q", h)
	}
	if h := upgradeHalfRolledBack(cp, "0.4.0", "/b"); !strings.Contains(h, "tw restore /b --yes") {
		t.Fatalf("a control plane's hint after a half-done rollback: %q", h)
	}
}

// TestUpgradeRollbackJoinedOtherHost: a joined host's backup goes back on
// that host only (issue #1098). tw upgrade rollback with another joined
// host's backup, whether tw upgrade or tw backup took it, would put that
// host's tw.json (its host ID) here: it is refused (bad_request) before
// anything changes, and the fix says to restore it on that host. --restore
// skips such a backup in this host's backups/, newer or not.
func TestUpgradeRollbackJoinedOtherHost(t *testing.T) {
	ctx := context.Background()
	prefix, s, own := upgradeRollbackJoinedFixture(t)
	t.Cleanup(func() { jsonOut = false })
	h3 := &state{Dir: t.TempDir(), Cfg: Config{Mode: ModeJoined, HostID: "h3", JoinMgmtURL: s.Cfg.JoinMgmtURL, CreatedAt: "x"}}
	if err := h3.save(); err != nil {
		t.Fatal(err)
	}
	upBk := filepath.Join(t.TempDir(), "20260102T000000Z-0.4.0")
	if _, err := backupMgmtTo(ctx, h3, upBk); err != nil {
		t.Fatal(err)
	}
	twBk := filepath.Join(t.TempDir(), "bk")
	if _, err := captureStdout(t, func() error { return cmdBackup([]string{"--state-dir", h3.Dir, "--out", twBk, "--json"}) }); err != nil {
		t.Fatalf("tw backup on h3: %v", err)
	}
	for _, bk := range []string{upBk, twBk} {
		err := cmdUpgradeRollback([]string{"--prefix", prefix, "--state-dir", s.Dir, bk, "--yes", "--json"})
		text := cliText(err)
		if cliCode(err) != "bad_request" || !strings.Contains(text, bk+" is host h3's backup") || !strings.Contains(text, "joined host h2") ||
			!strings.Contains(text, "restore it on host h3, the machine it was taken on: tw upgrade rollback "+bk+" --yes") {
			t.Fatalf("h3's backup %s on h2: %v\n%s", bk, err, text)
		}
		if v := upgradeRollbackRead(filepath.Join(prefix, "VERSION")); v != "0.5.0" {
			t.Fatalf("VERSION %s after a refusal", v)
		}
		if kept, _ := filepath.Glob(filepath.Join(s.Dir, "backups", "*-before-*")); len(kept) > 0 {
			t.Fatalf("a refusal kept %v", kept)
		}
		if s2, err := openState(s.Dir); err != nil || s2.Cfg.HostID != "h2" || s2.Cfg.HostnamePrefix != "after-" {
			t.Fatalf("tw.json after a refusal: %+v %v", s2.Cfg, err)
		}
	}
	// h3's tw upgrade backup in h2's backups/, newer than h2's own: --restore
	// takes h2's.
	if err := copyTree(upBk, filepath.Join(s.Dir, "backups", filepath.Base(upBk))); err != nil {
		t.Fatal(err)
	}
	if b, err := upgradeRollbackBackup(s, "", "0.4.0"); err != nil || b != own {
		t.Fatalf("the backup --restore takes on h2: %q %v, want its own %s", b, err, own)
	}
	stdout, err := captureStdout(t, func() error {
		return cmdUpgradeRollback([]string{"--prefix", prefix, "--state-dir", s.Dir, "--restore", "--yes", "--json"})
	})
	var v map[string]any
	if err != nil || json.Unmarshal([]byte(stdout), &v) != nil || v["restored"] != own {
		t.Fatalf("tw upgrade rollback --restore on h2: %v\n%s", err, stdout)
	}
	if s2, err := openState(s.Dir); err != nil || s2.Cfg.HostID != "h2" || s2.Cfg.HostnamePrefix != "before-" {
		t.Fatalf("tw.json after the rollback: %+v %v (want h2's backup's)", s2.Cfg, err)
	}
}

// TestUpgradeRollbackJoinedOlderBackup: what tw upgrade took on a joined
// host before #1098, tw.json with a mgmt/ beside it (and in it the empty
// mgmt.db of #1063), goes back as tw.json alone: tw upgrade rollback
// creates no <state>/mgmt and fences nothing.
func TestUpgradeRollbackJoinedOlderBackup(t *testing.T) {
	prefix, s, backup := upgradeRollbackJoinedFixture(t)
	t.Cleanup(func() { jsonOut = false })
	if err := os.MkdirAll(filepath.Join(backup, "mgmt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backup, "mgmt", "mgmt.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, err := captureStdout(t, func() error {
		return cmdUpgradeRollback([]string{"--prefix", prefix, "--state-dir", s.Dir, backup, "--yes", "--json"})
	})
	var v map[string]any
	if err != nil || json.Unmarshal([]byte(stdout), &v) != nil || v["store"] != storeNone || v["restoreGeneration"] != nil {
		t.Fatalf("tw upgrade rollback with an older joined backup: %v\n%s", err, stdout)
	}
	upgradeRollbackJoinedCheck(t, prefix, s.Dir) // upgrade_rollback_joined_test.go: no <state>/mgmt, tw.json back
	if fi, err := os.Stat(filepath.Join(backup, "mgmt", "mgmt.db")); err != nil || fi.Size() != 0 {
		t.Fatalf("the backup's mgmt.db: %v %v (want it untouched)", fi, err)
	}
}

// TestSuperviseDirs: the supervisor creates <state>/mgmt for a control
// plane and not for a joined host (issue #1098); the host agent's, the
// sockets' and the logs' dirs for both.
func TestSuperviseDirs(t *testing.T) {
	dir := t.TempDir()
	cp := &state{Dir: dir, Cfg: Config{Tailnet: "t.ts.net", HostID: "h1"}}
	jh := &state{Dir: dir, Cfg: Config{Mode: ModeJoined, HostID: "h2"}}
	mgmtDir := filepath.Join(dir, "mgmt")
	if !slices.Contains(superviseDirs(cp), mgmtDir) || slices.Contains(superviseDirs(jh), mgmtDir) {
		t.Fatalf("control plane %q, joined host %q", superviseDirs(cp), superviseDirs(jh))
	}
	for _, s := range []*state{cp, jh} {
		for _, d := range []string{s.runDir(), s.hostdRunDir(), filepath.Join(dir, "hostd"), s.logDir()} {
			if !slices.Contains(superviseDirs(s), d) {
				t.Fatalf("%s: %q lacks %s", s.Cfg.Mode, superviseDirs(s), d)
			}
		}
	}
}
