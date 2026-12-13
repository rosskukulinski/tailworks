package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/schema"
)

// upgradeRollbackJoinedFixture is upgradeRollbackFixture's prefix (tw
// 0.5.0 installed over 0.4.0) with the state dir of a host joined with tw
// up --join: tw.json in mode joined and no mgmt/. It holds the backup tw
// upgrade took there before it installed 0.5.0 (backupMgmt: tw.json alone;
// before #1098 an empty mgmt/ too), and tw.json changed after it.
func upgradeRollbackJoinedFixture(t *testing.T) (prefix string, s *state, backup string) {
	t.Helper()
	prefix, dir := upgradeRollbackFixture(t)
	if err := os.RemoveAll(filepath.Join(dir, "mgmt")); err != nil {
		t.Fatal(err)
	}
	s = &state{Dir: dir, Cfg: Config{Mode: ModeJoined, HostID: "h2", JoinMgmtURL: "https://tw-mgmt.t.ts.net", HostnamePrefix: "before-", CreatedAt: "x"}}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	backup = filepath.Join(dir, "backups", "20260101T000000Z-0.4.0")
	if _, err := backupMgmtTo(context.Background(), s, backup); err != nil {
		t.Fatal(err)
	}
	s.Cfg.HostnamePrefix = "after-"
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	return prefix, s, backup
}

// upgradeRollbackJoinedCheck asserts what a rollback with the joined
// host's tw upgrade backup leaves: tw 0.4.0 installed, the backup's
// tw.json, no <state>/mgmt, and the tw.json it replaced kept in one
// <state>/backups/<time>-before-rollback (without mgmt/).
func upgradeRollbackJoinedCheck(t *testing.T, prefix, dir string) (safety string) {
	t.Helper()
	if v, pv := upgradeRollbackRead(filepath.Join(prefix, "VERSION")), upgradeRollbackRead(filepath.Join(prefix, "VERSION.prev")); v != "0.4.0" || pv != "0.5.0" {
		t.Fatalf("after the rollback VERSION %s, VERSION.prev %s", v, pv)
	}
	if fileExists(filepath.Join(dir, "mgmt")) {
		t.Fatal("tw upgrade rollback on a joined host created <state>/mgmt")
	}
	s, err := openState(dir)
	if err != nil || !s.Cfg.joined() || s.Cfg.HostID != "h2" || s.Cfg.HostnamePrefix != "before-" {
		t.Fatalf("tw.json after the rollback: %+v %v (want the backup's)", s.Cfg, err)
	}
	kept, _ := filepath.Glob(filepath.Join(dir, "backups", "*-before-rollback"))
	if len(kept) != 1 || fileExists(filepath.Join(kept[0], "mgmt")) {
		t.Fatalf("safety backups: %v (want one, with no mgmt/)", kept)
	}
	if !joinedConfigAt(filepath.Join(kept[0], "tw.json")) {
		t.Fatalf("the safety backup %s holds no joined host's tw.json", kept[0])
	}
	var before Config
	if b, err := os.ReadFile(filepath.Join(kept[0], "tw.json")); err != nil || json.Unmarshal(b, &before) != nil || before.HostnamePrefix != "after-" {
		t.Fatalf("the safety backup's tw.json: %+v %v (want the one the rollback replaced)", before, err)
	}
	return kept[0]
}

// TestUpgradeRollbackRestoreJoinedHost is tw upgrade rollback --restore on
// a host joined with tw up --join (issue #1086). Its tw upgrade backup
// holds tw.json and no store: the rollback puts tw.json back and nothing
// else, creates no <state>/mgmt, runs no restore fence and prints no
// Postgres steps, in the text or the --json output ("store": "none").
func TestUpgradeRollbackRestoreJoinedHost(t *testing.T) {
	postgres := []string{"pg_restore", "restore-fence", "Postgres", "fenced", "restore generation"}
	t.Run("text", func(t *testing.T) {
		prefix, s, backup := upgradeRollbackJoinedFixture(t)
		// Without --yes and no terminal it asks first, about tw.json and
		// the host's data, not mgmt's store.
		err := cmdUpgradeRollback([]string{"--prefix", prefix, "--state-dir", s.Dir, "--restore"})
		if cliCode(err) != "confirmation_required" || strings.Contains(cliText(err), "mgmt's store") || !strings.Contains(cliText(err), "joined host") {
			t.Fatalf("without --yes: %v", err)
		}
		stdout, err := captureStdout(t, func() error {
			return cmdUpgradeRollback([]string{"--prefix", prefix, "--state-dir", s.Dir, "--restore", "--yes"})
		})
		if err != nil {
			t.Fatalf("tw upgrade rollback --restore on a joined host: %v\n%s", err, stdout)
		}
		for _, p := range postgres {
			if strings.Contains(stdout, p) {
				t.Fatalf("the output names %q:\n%s", p, stdout)
			}
		}
		if !strings.Contains(stdout, "✓ restore  "+backup) || !strings.Contains(stdout, "tw.json is as of "+filepath.Base(backup)) || !strings.Contains(stdout, "no restore fence") {
			t.Fatalf("the output:\n%s", stdout)
		}
		safety := upgradeRollbackJoinedCheck(t, prefix, s.Dir)
		if !strings.Contains(stdout, "✓ kept     "+safety) {
			t.Fatalf("the output doesn't name the safety backup %s:\n%s", safety, stdout)
		}
	})
	t.Run("json", func(t *testing.T) {
		prefix, s, backup := upgradeRollbackJoinedFixture(t)
		stdout, err := captureStdout(t, func() error {
			return cmdUpgradeRollback([]string{"--prefix", prefix, "--state-dir", s.Dir, "--restore", "--yes", "--json"})
		})
		if err != nil {
			t.Fatalf("tw upgrade rollback --restore --json on a joined host: %v\n%s", err, stdout)
		}
		for _, p := range postgres {
			if strings.Contains(stdout, p) {
				t.Fatalf("--json names %q:\n%s", p, stdout)
			}
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(stdout), &v); err != nil {
			t.Fatalf("--json: %v\n%s", err, stdout)
		}
		safety := upgradeRollbackJoinedCheck(t, prefix, s.Dir)
		if v["mode"] != "restore" || v["store"] != storeNone || v["restored"] != backup || v["safetyBackup"] != safety || v["next"] != nil || v["restoreGeneration"] != nil {
			t.Fatalf("--json: %s", stdout)
		}
		if probs, err := schema.CheckCLI("upgrade rollback", v); err != nil || len(probs) > 0 {
			t.Fatalf("tw upgrade rollback --json against the schema: %v %v", probs, err)
		}
	})
}

// TestUpgradeRollbackJoinedHost covers the rest of tw upgrade rollback on
// a joined host: the binaries alone (no store to check, tw.json kept and
// left as it is), a tw backup of the host (its Durable Object storage goes
// back too), and the refusals, each before anything changes: --restore
// with no backup of the previous release, a control-plane backup on the
// joined host, and the joined host's backup on a control plane.
func TestUpgradeRollbackJoinedHost(t *testing.T) {
	ctx := context.Background()
	t.Run("binary", func(t *testing.T) {
		prefix, s, _ := upgradeRollbackJoinedFixture(t)
		// What an older tw restore left on a joined host (#1063): an empty
		// mgmt.db is no store to ask about.
		leftover := &state{Dir: t.TempDir(), Cfg: s.Cfg}
		os.MkdirAll(filepath.Join(leftover.Dir, "mgmt"), 0o700)
		os.WriteFile(filepath.Join(leftover.Dir, "mgmt", "mgmt.db"), nil, 0o600)
		if why, err := upgradeRollbackNeedsRestore(ctx, leftover, "0.4.0"); why != "" || err != nil {
			t.Fatalf("needs restore on a joined host: %q %v", why, err)
		}
		stdout, err := captureStdout(t, func() error {
			return cmdUpgradeRollback([]string{"--prefix", prefix, "--state-dir", s.Dir, "--yes", "--json"})
		})
		var v map[string]any
		if err != nil || json.Unmarshal([]byte(stdout), &v) != nil || v["mode"] != "binary" || v["store"] != nil {
			t.Fatalf("tw upgrade rollback on a joined host: %v\n%s", err, stdout)
		}
		if upgradeRollbackRead(filepath.Join(prefix, "VERSION")) != "0.4.0" || fileExists(filepath.Join(s.Dir, "mgmt")) {
			t.Fatalf("after the rollback: VERSION %s, <state>/mgmt %v", upgradeRollbackRead(filepath.Join(prefix, "VERSION")), fileExists(filepath.Join(s.Dir, "mgmt")))
		}
		kept, _ := filepath.Glob(filepath.Join(s.Dir, "backups", "*-before-rollback", "tw.json"))
		if s2, err := openState(s.Dir); err != nil || s2.Cfg.HostnamePrefix != "after-" || len(kept) != 1 || v["safetyBackup"] != filepath.Dir(kept[0]) {
			t.Fatalf("tw.json (want it as it was) and its copy: %+v %v %v", s2.Cfg, err, kept)
		}
	})
	t.Run("tw backup", func(t *testing.T) {
		prefix, s, _ := upgradeRollbackJoinedFixture(t)
		do := filepath.Join(s.Dir, "hostd", "tenants", "t1", "workloads", "app", "do")
		os.MkdirAll(do, 0o700)
		writeDO := func(n string) {
			t.Helper()
			db, err := sql.Open("sqlite", filepath.Join(do, "object.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, q := range []string{"CREATE TABLE IF NOT EXISTS c (n TEXT NOT NULL)", "DELETE FROM c", "INSERT INTO c VALUES ('" + n + "')"} {
				if _, err := db.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
		}
		readDO := func(p string) (n string) {
			t.Helper()
			db, err := sql.Open("sqlite", filepath.Join(p, "object.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if err := db.QueryRow("SELECT n FROM c").Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		writeDO("backed up")
		out := filepath.Join(t.TempDir(), "bk")
		if _, err := captureStdout(t, func() error { return cmdBackup([]string{"--state-dir", s.Dir, "--out", out, "--json"}) }); err != nil {
			t.Fatalf("tw backup on the joined host: %v", err)
		}
		writeDO("after")
		s.Cfg.HostnamePrefix = "later-"
		if err := s.save(); err != nil {
			t.Fatal(err)
		}
		stdout, err := captureStdout(t, func() error {
			return cmdUpgradeRollback([]string{"--prefix", prefix, "--state-dir", s.Dir, out, "--yes"})
		})
		if err != nil {
			t.Fatalf("tw upgrade rollback <tw backup> on a joined host: %v\n%s", err, stdout)
		}
		if !strings.Contains(stdout, "tw.json and this host's Durable Object storage and R2 bytes are as of bk") || strings.Contains(stdout, "pg_restore") {
			t.Fatalf("the output:\n%s", stdout)
		}
		if n := readDO(do); n != "backed up" {
			t.Fatalf("DO storage after the rollback: %q (want the backup's)", n)
		}
		s2, err := openState(s.Dir)
		if err != nil || s2.Cfg.HostnamePrefix != "after-" || fileExists(filepath.Join(s.Dir, "mgmt")) {
			t.Fatalf("tw.json after the rollback: %+v %v (want the tw backup's), <state>/mgmt %v", s2.Cfg, err, fileExists(filepath.Join(s.Dir, "mgmt")))
		}
		// What it replaced is kept, as a joined host's backup tw restore
		// takes back.
		kept, _ := filepath.Glob(filepath.Join(s.Dir, "backups", "*-before-rollback"))
		var m backupManifest
		if len(kept) != 1 || readDO(filepath.Join(kept[0], "hostd", "tenants", "t1", "workloads", "app", "do")) != "after" {
			t.Fatalf("safety backups: %v", kept)
		}
		if b, err := os.ReadFile(filepath.Join(kept[0], backupManifestName)); err != nil || json.Unmarshal(b, &m) != nil || m.Store != storeNone || m.Hostd == nil {
			t.Fatalf("the safety backup's manifest: %v %s", err, b)
		}
	})
	t.Run("refused", func(t *testing.T) {
		prefix, s, backup := upgradeRollbackJoinedFixture(t)
		unchanged := func(what string, dir string) {
			t.Helper()
			if v := upgradeRollbackRead(filepath.Join(prefix, "VERSION")); v != "0.5.0" {
				t.Fatalf("%s: VERSION %s after a refusal", what, v)
			}
			if kept, _ := filepath.Glob(filepath.Join(dir, "backups", "*-before-*")); len(kept) > 0 {
				t.Fatalf("%s: a refusal kept %v", what, kept)
			}
		}
		// --restore with no backup of 0.4.0 here (a fleet upgrade run
		// installs without one).
		if err := os.RemoveAll(backup); err != nil {
			t.Fatal(err)
		}
		err := cmdUpgradeRollback([]string{"--prefix", prefix, "--state-dir", s.Dir, "--restore", "--yes", "--json"})
		if cliCode(err) != "bad_request" || !strings.Contains(cliText(err), "no backup of tw 0.4.0") || !strings.Contains(cliText(err), "joined host") || strings.Contains(cliText(err), "store can't go back") {
			t.Fatalf("--restore without a backup on a joined host: %v", err)
		}
		unchanged("no backup", s.Dir)

		// A control plane's backup (a SQLite store) on the joined host.
		cp := t.TempDir()
		cps := &state{Dir: cp, Cfg: Config{Tailnet: "t.ts.net", HostID: "h1", CreatedAt: "x"}}
		if err := cps.save(); err != nil {
			t.Fatal(err)
		}
		os.MkdirAll(filepath.Join(cp, "mgmt"), 0o700)
		cpBackup := filepath.Join(t.TempDir(), "20260101T000000Z-0.4.0")
		os.MkdirAll(filepath.Join(cpBackup, "mgmt"), 0o700)
		os.WriteFile(filepath.Join(cpBackup, "mgmt", "mgmt.db"), []byte("x"), 0o600)
		if err := copyTree(cps.configPath(), filepath.Join(cpBackup, "tw.json")); err != nil {
			t.Fatal(err)
		}
		err = cmdUpgradeRollback([]string{"--prefix", prefix, "--state-dir", s.Dir, cpBackup, "--yes", "--json"})
		if cliCode(err) != "bad_request" || !strings.Contains(cliText(err), "control-plane backup") || !strings.Contains(cliText(err), "joined host") {
			t.Fatalf("a control-plane backup on a joined host: %v", err)
		}
		unchanged("a control-plane backup", s.Dir)
		if s2, err := openState(s.Dir); err != nil || !s2.Cfg.joined() || s2.Cfg.HostnamePrefix != "after-" {
			t.Fatalf("tw.json after a refusal: %+v %v", s2.Cfg, err)
		}

		// The joined host's backup on the control plane, whether tw
		// upgrade took it (tw.json) or tw backup did.
		jBackup := filepath.Join(t.TempDir(), "20260101T000000Z-0.4.0")
		if _, err := backupMgmtTo(ctx, s, jBackup); err != nil {
			t.Fatal(err)
		}
		jTwBackup := filepath.Join(t.TempDir(), "bk")
		if _, err := captureStdout(t, func() error { return cmdBackup([]string{"--state-dir", s.Dir, "--out", jTwBackup, "--json"}) }); err != nil {
			t.Fatalf("tw backup on the joined host: %v", err)
		}
		for _, bk := range []string{jBackup, jTwBackup} {
			err = cmdUpgradeRollback([]string{"--prefix", prefix, "--state-dir", cp, bk, "--yes", "--json"})
			if cliCode(err) != "bad_request" || !strings.Contains(cliText(err), "joined host's backup") {
				t.Fatalf("the joined host's backup %s on a control plane: %v", bk, err)
			}
			unchanged("a joined host's backup", cp)
			if s2, err := openState(cp); err != nil || s2.Cfg.joined() || s2.Cfg.Tailnet != "t.ts.net" {
				t.Fatalf("the control plane's tw.json after a refusal: %+v %v", s2.Cfg, err)
			}
		}
		// tw upgrade rollback --restore on the control plane skips the
		// joined host's backup in its backups/.
		os.MkdirAll(filepath.Join(cp, "backups"), 0o700)
		if err := copyTree(jBackup, filepath.Join(cp, "backups", "20260102T000000Z-0.4.0")); err != nil {
			t.Fatal(err)
		}
		if err := copyTree(cpBackup, filepath.Join(cp, "backups", "20260101T000000Z-0.4.0")); err != nil {
			t.Fatal(err)
		}
		if b, err := upgradeRollbackBackup(cps, "", "0.4.0"); err != nil || filepath.Base(b) != "20260101T000000Z-0.4.0" {
			t.Fatalf("the backup to restore on the control plane: %q %v, want its own", b, err)
		}
	})
}
