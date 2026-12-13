package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// tw upgrade rollback on a joined host (tw up --join; issue #1086). There
// is no control plane on it (backup_joined.go): no store, no custody, no
// restore fence. Without --restore the binaries go back alone: there is no
// store the previous release could fail to open. With --restore, or a
// backup dir, the rollback puts back what a joined host's backup holds,
// its tw.json (with the join settings) and, when tw backup took it, hostd/
// (Durable Object storage and R2 bytes), and nothing else: no
// <state>/mgmt, no restore fence, no Postgres steps, and "store": "none"
// in --json. A joined host's backup goes back on that same host only (its
// tw.json names the host ID; #1098), and a control plane's never does.
// Either way tw.json is kept first, in
// <state>/backups/<time>-before-rollback; the hostd/ data a restore
// replaces moves there too (restoreHostd).

// upgradeRollbackFitsJoined is upgradeRollbackFits when this machine is a
// joined host or the backup in dir is one's: each goes only with the other,
// and a joined host takes its own backup only, not another host's.
func upgradeRollbackFitsJoined(s *state, dir string, m backupManifest) error {
	joined := joinedBackup(dir, m) // backup_joined.go
	mine := "tw upgrade rollback <backup-dir>   (one of this machine's, in " + filepath.Join(s.Dir, "backups") + ")"
	host := backupHostID(dir)
	switch {
	case joined && s.Cfg.joined() && host != "" && host != s.Cfg.HostID:
		return fail("bad_request", dir+" is host "+host+"'s backup, and this machine is joined host "+s.Cfg.HostID+": its tw.json would make this machine "+host+" (its host ID and join settings)").
			withFix("restore it on host "+host+", the machine it was taken on: tw upgrade rollback "+dir+" --yes", "here: "+mine)
	case joined && s.Cfg.joined():
		return nil
	case joined:
		return fail("bad_request", dir+" is a joined host's backup (its tw.json, and its Durable Object storage and R2 bytes when tw backup took it; no control plane), and this machine is not a joined host").
			withFix("roll back the joined host it came from, there: tw upgrade rollback "+dir+" --yes", "here: "+mine)
	case !fileExists(filepath.Join(dir, "mgmt")) && !fileExists(filepath.Join(dir, backupManifestName)):
		return fail("bad_request", dir+" is not a tw backup (no backup.json, no mgmt/, and no tw.json of a joined host)").withFix(mine)
	}
	return fail("bad_request", dir+" is a control-plane backup (store "+m.Store+"), and this machine is a joined host (tw up --join) with no mgmt to restore it into").
		withFix("a control-plane backup goes back on its mgmt machine (tw upgrade rollback or tw restore there)", "here: "+mine)
}

// backupHostID is the host ID in the tw.json of the backup in dir: ""
// when it has none, or one this tw can't read.
func backupHostID(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "tw.json"))
	if err != nil {
		return ""
	}
	var c Config
	if json.Unmarshal(b, &c) != nil {
		return ""
	}
	return c.HostID
}

// upgradeRollbackNoJoinedBackup is --restore's refusal on a joined host
// that has no backup of prev: a fleet upgrade run installs without one.
func upgradeRollbackNoJoinedBackup(s *state, prev string) error {
	return fail("bad_request", "no backup of tw "+prev+" in "+filepath.Join(s.Dir, "backups")+" (tw upgrade takes one before it installs; a fleet upgrade run doesn't): nothing to put back on this joined host").
		withFix("the binaries only (a joined host has no store to go back): tw upgrade rollback --yes",
			"or name a backup tw backup took on this host: tw upgrade rollback <backup-dir> --yes")
}

// upgradeRollbackKeepJoined keeps what a rollback replaces on a joined
// host, before anything changes: tw.json, in
// <state>/backups/<time>-before-rollback. There is no mgmt/ to copy.
func upgradeRollbackKeepJoined(s *state) (string, error) {
	safety := filepath.Join(s.Dir, "backups", time.Now().UTC().Format("20060102T150405Z")+"-before-rollback")
	err := os.MkdirAll(safety, 0o700)
	if err == nil {
		err = copyFile(s.configPath(), filepath.Join(safety, "tw.json")) // backup_hostd.go
	}
	if err != nil {
		return "", fail("upgrade_failed", "could not keep "+s.configPath()+" in "+safety+" first: "+err.Error()).
			withFix("make room in " + filepath.Join(s.Dir, "backups") + ", then tw upgrade rollback again")
	}
	return safety, nil
}

// upgradeRollbackRestoreJoined puts a joined host's backup back, with
// tailworks stopped and tw.json already kept in safety: hostd/ when the
// backup holds it (what it replaces moves into safety), then tw.json,
// whole or not at all. Nothing of mgmt: no <state>/mgmt, no restore fence.
func upgradeRollbackRestoreJoined(s *state, backup, safety string, m backupManifest) error {
	if !s.Cfg.joined() || !joinedBackup(backup, m) {
		return errors.New("a joined host's backup goes back on that host only, and a control plane's on its mgmt machine")
	}
	if m.Hostd != nil {
		if safety == "" {
			safety = filepath.Join(s.Dir, "backups", time.Now().UTC().Format("20060102T150405Z")+"-before-rollback")
		}
		if err := restoreHostd(s, backup, safety); err != nil { // backup_hostd.go
			return fmt.Errorf("hostd: %w", err)
		}
	}
	if !fileExists(filepath.Join(backup, "tw.json")) {
		return nil
	}
	if err := copyFile(filepath.Join(backup, "tw.json"), s.configPath()); err != nil {
		return fmt.Errorf("tw.json: %w", err)
	}
	return nil
}

// upgradeRollbackJoinedRestored is tw upgrade rollback's last line after a
// joined host's backup went back.
func upgradeRollbackJoinedRestored(backup string) string {
	what := "tw.json is"
	if m, err := upgradeRollbackManifest(backup); err == nil && m.Hostd != nil {
		what = "tw.json and this host's Durable Object storage and R2 bytes are"
	}
	return what + " as of " + filepath.Base(backup) + " (a joined host has no store, so no restore fence)"
}

// upgradeRollbackJoinedWhat is the confirmation's text for --restore (or
// a backup dir) on a joined host.
func upgradeRollbackJoinedWhat(backup string) string {
	return "rolling back restores " + backup + " on this joined host: tw.json and, when the backup holds them, the host's Durable Object storage and R2 bytes go back to it, and every change made since is lost (the current state is kept in <state>/backups first)"
}
