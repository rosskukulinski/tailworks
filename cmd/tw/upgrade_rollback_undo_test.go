package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The fix a failed tw upgrade rollback prints puts back the state it kept
// first (<state>/backups/<time>-before-rollback; upgradeRollbackUndo).
// A control plane's says tw restore of it, as before. A joined host's
// can't (#1098): tw restore leaves tw.json alone there and refuses a
// safety backup that holds only tw.json, so tw.json is copied back, after
// tw restore of the Durable Object storage a restore moved aside. Each
// joined case runs the fix and checks it puts the state back.

// undoDO writes n into the Durable Object storage in dir, or reads it
// back (n == "").
func undoDO(t *testing.T, dir, n string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "object.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if n == "" {
		if err := db.QueryRow("SELECT n FROM c").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, q := range []string{"CREATE TABLE IF NOT EXISTS c (n TEXT NOT NULL)", "DELETE FROM c", "INSERT INTO c VALUES ('" + n + "')"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return n
}

// undoSafety is the one safety backup the failed rollback kept in dir.
func undoSafety(t *testing.T, dir string) string {
	t.Helper()
	kept, _ := filepath.Glob(filepath.Join(dir, "backups", "*-before-rollback"))
	if len(kept) != 1 {
		t.Fatalf("safety backups: %v, want one", kept)
	}
	return kept[0]
}

// undoFix runs tw upgrade rollback, which must fail with upgrade_failed,
// and returns its fix lines.
func undoFix(t *testing.T, args ...string) []string {
	t.Helper()
	t.Cleanup(func() { jsonOut = false })
	_, err := captureStdout(t, func() error { return cmdUpgradeRollback(append(args, "--yes", "--json")) })
	if cliCode(err) != "upgrade_failed" {
		t.Fatalf("tw upgrade rollback: %v, want upgrade_failed", err)
	}
	return asCLIErr(err).Fix
}

// failInstall makes the prefix's install.sh fail, as install.sh
// --rollback would on a full disk.
func failInstall(t *testing.T, prefix string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(prefix, "install.sh"), []byte("#!/bin/sh\necho 'install.sh: no space left' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestUpgradeRollbackRestoreFailedFix: the restore fails after the state
// it replaces was kept.
func TestUpgradeRollbackRestoreFailedFix(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file whatever its mode")
	}
	t.Run("joined", func(t *testing.T) {
		// A tw backup of the joined host, with its DO storage; then the
		// storage and tw.json change. The backup's storage can't be read,
		// so the restore fails after it moved the host's own aside.
		prefix, s, _ := upgradeRollbackJoinedFixture(t)
		do := filepath.Join(s.Dir, "hostd", "tenants", "t1", "workloads", "app", "do")
		undoDO(t, do, "backed up")
		bk := filepath.Join(t.TempDir(), "bk")
		if _, err := captureStdout(t, func() error { return cmdBackup([]string{"--state-dir", s.Dir, "--out", bk, "--json"}) }); err != nil {
			t.Fatalf("tw backup on the joined host: %v", err)
		}
		undoDO(t, do, "after")
		s.Cfg.HostnamePrefix = "later-"
		if err := s.save(); err != nil {
			t.Fatal(err)
		}
		bkDO := filepath.Join(bk, "hostd", "tenants", "t1", "workloads", "app", "do")
		if err := os.Chmod(bkDO, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(bkDO, 0o700) })
		fix := undoFix(t, "--prefix", prefix, "--state-dir", s.Dir, bk)
		safety := undoSafety(t, s.Dir)
		want := []string{
			"tw restore " + safety + " --yes   (puts this host's Durable Object storage and R2 bytes from before back)",
			"cp " + filepath.Join(safety, "tw.json") + " " + s.configPath() + "   (puts the tw.json from before back), then tw up",
		}
		if !slices.Equal(fix, want) {
			t.Fatalf("the fix on a joined host:\n%q\nwant\n%q", fix, want)
		}
		// The fix puts it back.
		t.Cleanup(func() { jsonOut = false })
		if _, err := captureStdout(t, func() error { return cmdRestore([]string{"--state-dir", s.Dir, safety, "--yes", "--json"}) }); err != nil {
			t.Fatalf("%s: %v", fix[0], err)
		}
		if err := copyFile(filepath.Join(safety, "tw.json"), s.configPath()); err != nil {
			t.Fatal(err)
		}
		if n := undoDO(t, do, ""); n != "after" {
			t.Fatalf("DO storage after the fix: %q, want the one from before the rollback", n)
		}
		if s2, err := openState(s.Dir); err != nil || s2.Cfg.HostnamePrefix != "later-" || fileExists(filepath.Join(s.Dir, "mgmt")) {
			t.Fatalf("tw.json after the fix: %+v %v (want the one from before the rollback)", s2.Cfg, err)
		}
	})
	t.Run("control plane", func(t *testing.T) {
		prefix, dir := upgradeRollbackFixture(t)
		s, err := openState(dir)
		if err != nil {
			t.Fatal(err)
		}
		bk := filepath.Join(dir, "backups", "20260101T000000Z-0.4.0")
		if _, err := backupMgmtTo(context.Background(), s, bk); err != nil {
			t.Fatal(err)
		}
		db := filepath.Join(bk, "mgmt", "mgmt.db")
		if err := os.Chmod(db, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(db, 0o600) })
		fix := undoFix(t, "--prefix", prefix, "--state-dir", dir, bk)
		if want := []string{"tw restore " + undoSafety(t, dir) + " --yes   (puts the state from before back), then tw up"}; !slices.Equal(fix, want) {
			t.Fatalf("the fix on a control plane:\n%q\nwant\n%q", fix, want)
		}
	})
}

// TestUpgradeRollbackInstallFailedFix: install.sh --rollback fails after
// the backup went back.
func TestUpgradeRollbackInstallFailedFix(t *testing.T) {
	t.Run("joined", func(t *testing.T) {
		// The joined host's tw upgrade backup is tw.json alone: its safety
		// backup too, which tw restore refuses on a joined host.
		prefix, s, _ := upgradeRollbackJoinedFixture(t)
		failInstall(t, prefix)
		fix := undoFix(t, "--prefix", prefix, "--state-dir", s.Dir, "--restore")
		safety := undoSafety(t, s.Dir)
		want := []string{
			"cp " + filepath.Join(safety, "tw.json") + " " + s.configPath() + "   (if tw.json went back), then tw up",
			"tw doctor",
		}
		if !slices.Equal(fix, want) {
			t.Fatalf("the fix on a joined host:\n%q\nwant\n%q", fix, want)
		}
		if s2, err := openState(s.Dir); err != nil || s2.Cfg.HostnamePrefix != "before-" {
			t.Fatalf("tw.json after the restore: %+v %v (want the backup's)", s2.Cfg, err)
		}
		// The fix puts it back.
		if err := copyFile(filepath.Join(safety, "tw.json"), s.configPath()); err != nil {
			t.Fatal(err)
		}
		if s2, err := openState(s.Dir); err != nil || s2.Cfg.HostnamePrefix != "after-" {
			t.Fatalf("tw.json after the fix: %+v %v (want the one from before the rollback)", s2.Cfg, err)
		}
		if v := upgradeRollbackRead(filepath.Join(prefix, "VERSION")); v != "0.5.0" {
			t.Fatalf("VERSION %s after install.sh --rollback failed", v)
		}
	})
	t.Run("control plane", func(t *testing.T) {
		prefix, dir := upgradeRollbackFixture(t)
		failInstall(t, prefix)
		fix := undoFix(t, "--prefix", prefix, "--state-dir", dir)
		if want := []string{"tw restore " + undoSafety(t, dir) + " --yes   (if the store went back), then tw up", "tw doctor"}; !slices.Equal(fix, want) {
			t.Fatalf("the fix on a control plane:\n%q\nwant\n%q", fix, want)
		}
	})
}
