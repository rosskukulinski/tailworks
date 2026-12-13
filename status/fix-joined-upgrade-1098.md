Last update: 2026-12-13 11:10 PT. tw upgrade on a joined host touches no store (issue #1098).

# fix-joined-upgrade-1098

Issue #1098: on a host joined with `tw up --join` (no control plane),
`tw upgrade`'s plan, backup, automatic rollback and hints still assumed a
store. Builds on #1085 (`backup_joined.go`) and #1097
(`upgrade_rollback_joined.go`).

## What changed

- `cmd/tw/upgrade_joined.go` (new): the joined-host plan
  (`upgradePlanJoined`: back up tw.json, wait for the host agent, put tw.json
  back; no contract migrations), `upgradeSchema` (no `mgmt.CheckSchema` on a
  joined host), `upgradeBackupJoined` (tw.json alone, no `mgmt/`),
  `rollbackRestoreJoined` (the automatic rollback's restore: tw.json, via
  `upgradeRollbackRestoreJoined`), and the hint helpers `upgradeLogsHint`,
  `upgradeBackupHolds`, `upgradeHalfRolledBack`.
- `cmd/tw/upgrade.go`: one-line hooks into those; `rollback()` runs no restore
  fence on a joined host. Control-plane texts are unchanged.
- `cmd/tw/upgrade_rollback.go`: the two restart hints use `upgradeLogsHint`;
  `upgradeRollbackHealthTimeout` is a var (tests shorten it).
- `cmd/tw/upgrade_rollback_joined.go`: a joined backup whose tw.json names
  another host ID is refused (`bad_request`, before anything changes);
  `--restore` skips it (`backupHostID`).
- `cmd/tw/backup_joined.go`: `backupJoinedConfig` shared by `tw backup` and
  `tw upgrade`'s backup.
- `cmd/tw/up_join.go` + one line in `cmd/tw/up.go`: `superviseDirs` leaves
  `<state>/mgmt` out on a joined host.
- Docs: upgrading.md, hosts.md, errors.md (`upgrade_failed`), operations.md.
  Release note: `changes/fix-joined-upgrade-1098.md`.

## Item 3 (automatic rollback): reproduced before the fix

`TestUpgradeJoinedHostAutoRollback` on unmodified master (a joined host with
the empty `<state>/mgmt/mgmt.db` of #1063, running, upgraded to a release
whose host agent never answers):

```
upgrade_failed: health check failed (host agent: Get "http://mgmt/v1/status": dial unix …/hostd.sock: connect: no such file or directory after 1s) and the rollback failed too: restore fence: SQL logic error: no such table: leases (1)
```

`install.sh --rollback` had run (VERSION back at the old release), but
tailworks was not restarted, `mgmt.db` grew from 0 to 20 KB (the fence
created its tables), and the upgrade's backup held a VACUUM INTO copy of the
empty store. The printed fix (`tw down; tw restore <backup> --yes; tw up`)
fails too on a joined host. With the fix the test passes: the backup is
tw.json alone, the file is untouched, 9.0.0's `tw up` runs.

## Item 5: nothing relies on `<state>/mgmt` on a joined host

The sandbox deny list resolves a missing path through its parent (Seatbelt
keeps the subpath rule; Landlock is allow-list), `tw doctor`'s custody check
skips joined hosts, `loopback.json` reads tolerate a missing file, uninstall
lists it only if present. Nothing else creates or reads it there.

## Tests

New cmd/tw tests (`cmd/tw/upgrade_joined_test.go`): `TestUpgradeJoinedHostPlan`
(stopped and running, text and `--json`: no store, custody or
`<state>/mgmt` step, no contract migrations; a control plane's plan still
has both), `TestUpgradeJoinedHostAutoRollback` (the item 3 repro: no fence, no
store failure, tw.json back, 9.0.0 restarted, hostd hint),
`TestUpgradeJoinedHostNoRollback` (hints, then `tw upgrade rollback` whose
health check fails: hostd hint), `TestUpgradeRollbackJoinedDidntStart`,
`TestUpgradeRollbackJoinedOtherHost` (tw upgrade's and tw backup's backup of
host h3 refused on h2, nothing changed; `--restore` takes h2's own),
`TestUpgradeRollbackJoinedOlderBackup` (a pre-#1098 backup with an empty
`mgmt/`), `TestSuperviseDirs`. `e2e/twupgrade/join_test.go` now also checks
that the joined host never gets a `<state>/mgmt`, and ends with `tw upgrade`
to a release that doesn't start, with the #1063 leftover `mgmt.db` in place.

- `go test ./cmd/tw -run 'TestUpgradeJoined|TestUpgradeRollbackJoined|TestSuperviseDirs|TestUpgradeRollback|TestUpgradePlanGolden|TestBackupRestoreJoinedHost|TestUpgradeRestore|TestUpgradeRefuses|TestUpgradeAccepts' -count=1 -v`:
  all pass (`ok … cmd/tw 5.563s`).
- `make lint`: pass (`check-changes: ok (no upgrade-relevant paths changed)`,
  `check-secrets: ok`).
- `make test`: pass (`ok … cmd/tw 128.953s`, `mgmt 180.907s`,
  `hostd 256.266s`; JS `fail 0`).
- `make e2e-tw-upgrade`: pass (`TestJoinedHostFleetUpgrade` 49.46s, with
  "✓ tw upgrade to a 0.9.1 that doesn't start rolled back to 0.9.0 on the
  joined host (tw.json, no store), in 13s"; `TestTwUpgradeSingleMachine`
  74.14s; `TestUpDownBudget` 3.68s).
- Not run: `make e2e-upgrade` (changes-check calls no path upgrade-relevant).
  The new e2e step was not run against master; the cmd/tw test above is
  the repro there.
