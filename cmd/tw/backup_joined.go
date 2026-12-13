package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// tw backup and tw restore on a joined host (tw up --join, up_join.go;
// issue #1063). A joined host has no control plane: no store, no custody,
// no mgmt node. Its backup is the hostd part of a tw backup (each
// workload's Durable Object storage and the fs backend's R2 bytes,
// backup_hostd.go) plus tw.json, and its backup.json says "store": "none".
// tw restore of it puts hostd/ back and leaves tw.json and the host's node
// state alone; there is no restore fence to run here, because the leases
// are in mgmt's store on the mgmt machine, which did not go back in time.
// A control-plane backup is refused on a joined host, and a joined host's
// backup on a control plane: each goes back where it was taken.

// storeNone is backup.json's "store" (and "custody") for a joined host's
// backup: there is no store and no custody on the machine it was taken on.
const storeNone = "none"

// storeOfState is backup.json's "store" for a backup of s: "sqlite",
// "postgres", or "none" on a joined host.
func storeOfState(s *state) string {
	switch {
	case s.Cfg.joined():
		return storeNone
	case !s.Cfg.storeIsSQLite():
		return "postgres"
	}
	return "sqlite"
}

// custodyOfState is backup.json's "custody" for a backup of s: "file",
// "setec", or "none" on a joined host (custody is mgmt's).
func custodyOfState(s *state) string {
	if s.Cfg.joined() {
		return storeNone
	}
	return custodyName(s.Cfg.Custody)
}

// backupJoined is tw backup's copy on a joined host: hostd/ around a copy
// of tw.json, the way backupHostd copies it around mgmt's snapshot on a
// control plane. Nothing of mgmt exists here, so no mgmt/ is written and
// the store is neither copied nor checked.
func backupJoined(ctx context.Context, s *state, dst string) (*hostdBackup, error) {
	return backupHostd(ctx, s, dst, func() error { return backupJoinedConfig(s, dst) })
}

// backupJoinedConfig copies a joined host's tw.json into dst, all its
// backup holds besides hostd/: tw backup's (backupJoined), and tw
// upgrade's before it installs (upgradeBackupJoined), which has no hostd/.
func backupJoinedConfig(s *state, dst string) error {
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	return copyTree(filepath.Join(s.Dir, "tw.json"), filepath.Join(dst, "tw.json"))
}

// joinedNotIncluded is what a joined host's backup leaves to the mgmt
// machine's backup.
func joinedNotIncluded(s *state) string {
	where := "the mgmt machine"
	if s.Cfg.JoinMgmtURL != "" {
		where += " (" + s.Cfg.JoinMgmtURL + ")"
	}
	return "the control plane (mgmt's store, custody and node state): tw backup on " + where
}

// printJoinedBackup is tw backup's output on a joined host: no custody key
// or node key is in it, and the restore hint is for this host.
func printJoinedBackup(res backupResult) {
	m := res.Manifest
	fmt.Printf("✓ backup   %s (%s; a joined host: Durable Object storage and R2 bytes, no control plane)\n", res.Backup, humanBytes(res.Bytes))
	if m.Hostd != nil {
		fmt.Printf("✓ hostd    DO storage of %d workload(s) (%d databases), %d R2 blob(s) (%s)\n", len(m.Hostd.Workloads), m.Hostd.Databases, m.Hostd.R2Blobs, humanBytes(m.Hostd.R2Bytes))
	}
	for _, n := range m.NotIncluded {
		fmt.Println("  not included:", n)
	}
	fmt.Printf("  restore, on this host: tw down && tw restore %s && tw up\n", res.Backup)
}

// stateIsJoined reports whether the state dir flagVal names is a joined
// host, from its tw.json alone. tw restore asks for confirmation before it
// opens the state (confirmDestroy comes first), and the question says what
// a restore replaces on this machine.
func stateIsJoined(flagVal string) bool {
	d, err := stateDirFrom(flagVal)
	if err != nil {
		return false
	}
	return joinedConfigAt(filepath.Join(d, "tw.json"))
}

// joinedConfigAt reports whether the tw.json at path says mode "joined".
func joinedConfigAt(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var c Config
	return json.Unmarshal(b, &c) == nil && c.joined()
}

// joinedBackup reports whether the backup in dir is a joined host's:
// backup.json says "store": "none", or its tw.json says mode "joined". A
// control plane's tw.json never does, so the second also catches what an
// older tw took on a joined host: a tw upgrade backup (tw.json alone), and
// a tw backup whose backup.json says "sqlite" beside an empty mgmt/mgmt.db
// (#1063). Its hostd/ is right, and it holds no control plane to restore.
func joinedBackup(dir string, m backupManifest) bool {
	return m.Store == storeNone || joinedConfigAt(filepath.Join(dir, "tw.json"))
}

// joinedBackupElsewhere is tw restore's refusal of a joined host's backup
// on a machine that isn't a joined host: a control plane, or a state dir
// that isn't set up yet (a machine that takes a lost host's place joins
// first, then restores).
func joinedBackupElsewhere(s *state, dir string) error {
	why := "this machine is a control plane (mgmt runs here)"
	fix := []string{"restore it on the joined host it came from: tw down && tw restore " + dir + " --yes && tw up"}
	if !s.configured() {
		why = "tw is not set up in " + s.Dir
		fix = append(fix, "or join this machine first (tw up --join <host-id>.join.env, from tw host add on the mgmt machine), then: tw down && tw restore "+dir+" --yes && tw up")
	}
	return fail("bad_request", dir+" is a joined host's backup (its Durable Object storage and R2 bytes; no control plane), and "+why).withFix(fix...)
}

// restoreJoined is tw restore on a joined host, tailworks stopped: the
// backup's hostd/ goes back (what it replaces is kept in
// <state>/backups/<time>-before-restore), tw.json and the host's node
// state stay, and there is no fence to run. A control-plane backup is
// refused: it goes back on the mgmt machine.
func restoreJoined(s *state, dir string, m backupManifest) (restoreResult, error) {
	if m.Store != storeNone {
		return restoreResult{}, fail("bad_request", dir+" is a control-plane backup (store "+m.Store+"), and this machine is a joined host (tw up --join) with no mgmt to restore it into").
			withFix("restore it on the mgmt machine: tw down && tw restore "+dir+" --yes && tw up",
				"this host's own backup (its Durable Object storage and R2 bytes): tw backup, here")
	}
	if m.Hostd == nil {
		return restoreResult{}, fail("bad_request", "nothing in "+dir+" to restore on a joined host: it holds no Durable Object storage or R2 bytes (a tw upgrade backup holds tw.json only)").
			withFix("a backup tw backup took on this host (its Durable Object storage and R2 bytes)")
	}
	res := restoreResult{Restored: dir, Store: storeNone}
	safety := safetyDirFor(s)
	if err := restoreHostd(s, dir, safety); err != nil { // backup_hostd.go
		return res, fail("restore_failed", "restore hostd: "+err.Error()).withFix("tw restore " + safety + " --yes   (puts the state from before back)")
	}
	if fileExists(safety) { // something was replaced
		res.SafetyBackup = safety
	}
	res.Hostd = true
	return res, nil
}

// safetyDirFor is <state>/backups/<time>-before-restore, one not in use
// yet: a restore of the safety backup a second earlier would otherwise
// move what it replaces into the backup it is restoring.
func safetyDirFor(s *state) string {
	base := filepath.Join(s.Dir, "backups", time.Now().UTC().Format("20060102T150405Z")+"-before-restore")
	d := base
	for i := 2; fileExists(d); i++ {
		d = fmt.Sprintf("%s-%d", base, i)
	}
	return d
}

// printJoinedRestore is tw restore's output on a joined host.
func printJoinedRestore(res restoreResult, s *state) {
	fmt.Printf("✓ restore  %s → %s\n", res.Restored, s.Dir)
	fmt.Println("✓ hostd    Durable Object storage and R2 bytes as of the backup (tw.json and this host's node state stay)")
	if res.SafetyBackup != "" {
		fmt.Printf("  the state it replaced: %s\n", res.SafetyBackup)
	}
	fmt.Println("  no restore fence here: the leases are in mgmt's store, on the mgmt machine")
	fmt.Println("  next: tw up")
}
