package main

import (
	"context"
	"path/filepath"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// tw upgrade on a joined host (tw up --join; issue #1098). A joined host
// has no control plane (backup_joined.go): no store, no custody, no mgmt
// log. So no step of tw upgrade there reads, copies, restores or fences a
// store, not even the empty <state>/mgmt/mgmt.db an older tw restore could
// leave behind (#1063):
//
//   - the plan backs up tw.json and puts it back on a rollback, and lists
//     no contract migrations: they run in mgmt's store, on the mgmt
//     machine, and don't stop this host's rollback;
//   - no store's schema is checked before or after the install;
//   - the backup is tw.json alone, with no mgmt/ (backupMgmtTo);
//   - the automatic rollback puts that tw.json back and runs no restore
//     fence (rollback, upgrade.go);
//   - the hints name the host agent's log, which is the one there.
//
// tw upgrade rollback does the same (upgrade_rollback_joined.go), and when
// it fails, its fix copies tw.json back from the state it kept first
// (upgradeRollbackUndo). The supervisor creates no <state>/mgmt on a
// joined host (superviseDirs), snapshotDeployments asks no mgmt there, and
// tw custody refuses there (custody_joined.go).

// upgradePlanJoined is localPlanFor's plan on a joined host: its steps back
// up tw.json and wait for the host agent, and it has no contract
// migrations.
func upgradePlanJoined(p *localPlan, s *state, cur string) {
	p.ContractMigrations = []string{}
	p.Steps = []string{
		"back up " + s.configPath() + " into " + filepath.Join(s.Dir, "backups") + " (a joined host's control plane is backed up on the mgmt machine)",
		"stop tw",
		"install tw " + p.To + " (the current release is kept as bin.prev / share.prev)",
		"start tailworks and wait until the host agent answers",
		"if it doesn't: roll back to " + cur + " and put that tw.json back",
	}
}

// upgradeSchema is the store's schema as tw upgrade sees it before and
// after it installs: a contract migration in between means no automatic
// rollback. A joined host has no store, so nothing is opened there.
func upgradeSchema(ctx context.Context, s *state) mgmt.SchemaStatus {
	if s.Cfg.joined() {
		return mgmt.SchemaStatus{}
	}
	dsn, _ := s.Cfg.storeDSN(s.Dir) // up_store.go
	st, _ := mgmt.CheckSchema(ctx, dsn)
	return st
}

// upgradeBackupJoined is backupMgmtTo on a joined host: tw.json into dst
// (backup_joined.go), and no mgmt/.
func upgradeBackupJoined(s *state, dst string) (string, error) {
	if err := backupJoinedConfig(s, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// rollbackRestoreJoined is the automatic rollback's restore on a joined
// host: the tw.json tw upgrade backed up goes back (the new release may
// have rewritten it in a format the previous one can't read), and nothing
// of mgmt (upgradeRollbackRestoreJoined).
func rollbackRestoreJoined(s *state, backup string) error {
	m, err := upgradeRollbackManifest(backup) // upgrade_rollback.go
	if err != nil {
		return err
	}
	return upgradeRollbackRestoreJoined(s, backup, "", m) // upgrade_rollback_joined.go
}

// upgradeLogsHint is the log a failed upgrade or rollback points to: the
// host agent's on a joined host, which runs no mgmt, else mgmt's.
func upgradeLogsHint(s *state) string {
	if s.Cfg.joined() {
		return "tw logs --component hostd"
	}
	return "tw logs --component mgmt"
}

// upgradeBackupHolds is what tw upgrade's backup puts back with the
// release: tw.json on a joined host, else the store.
func upgradeBackupHolds(s *state) string {
	if s.Cfg.joined() {
		return "tw.json"
	}
	return "store"
}

// upgradeHalfRolledBack is the hint for an automatic rollback that failed
// after the release went back (VERSION says cur). On a control plane the
// store may not have: tw restore puts it back. On a joined host tw.json
// went back before the release did, and only the restart is left.
func upgradeHalfRolledBack(s *state, cur, backup string) string {
	if s.Cfg.joined() {
		return "if it says " + cur + " (the release and tw.json went back; a joined host has no store): tw up   (" + upgradeLogsHint(s) + " if it doesn't start)"
	}
	return "if it says " + cur + " (the release went back, the store didn't): tw down; tw restore " + backup + " --yes; tw up"
}

// upgradeRollbackUndo is the fix for a tw upgrade rollback that failed
// after it kept the state it replaces in safety: what puts that state
// back, with why (a control plane) or whyJoined (a joined host) saying
// when. On a control plane that is tw restore of safety. On a joined host
// tw restore leaves tw.json alone and refuses a safety backup that holds
// only tw.json, so tw.json is copied back by hand, after tw restore of the
// Durable Object storage and R2 bytes a restore moved into safety (when it
// did, restoreHostd gave safety its backup.json).
func upgradeRollbackUndo(s *state, safety, why, whyJoined string) []string {
	if !s.Cfg.joined() {
		return []string{"tw restore " + safety + " --yes   (" + why + "), then tw up"}
	}
	var fix []string
	if fileExists(filepath.Join(safety, backupManifestName)) {
		fix = append(fix, "tw restore "+safety+" --yes   (puts this host's Durable Object storage and R2 bytes from before back)")
	}
	return append(fix, "cp "+filepath.Join(safety, "tw.json")+" "+s.configPath()+"   ("+whyJoined+"), then tw up")
}
