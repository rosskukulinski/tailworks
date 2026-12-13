Last update: 2026-12-13 12:02 PT. CI fix: the stand-in supervisor waits until it counts as running (Linux exec race).

# fix-joined-upgrade-1098

## CI fix: the stand-in supervisor on Linux

CI (`make test` on ubuntu) failed `TestUpgradeRollbackJoinedDidntStart`:
"the stand-in supervisor doesn't count as running". On Linux `pidAlive`
counts only a tailworks binary, by `/proc/<pid>/cmdline`, and right after
`exec.Cmd.Start` returns that can still be empty or the parent's (the
child's exec hasn't set up its argv yet). In the Lima VM `twd-dev`
(Linux 6.8 arm64), pinned to one CPU next to two busy loops, the old
check (start, write the pid file, check once) found the stand-in not
running in 473 of 2000 starts, and 3 of 40 runs of the four stand-in
tests failed; with `standInSupervisor` polling `supervisorAlive` (30 s
deadline) all 40 passed. macOS has no such check (no `/proc`).

- Linux (Lima `twd-dev`, git-archived branch):
  `go test -count=1 -run 'TestUpgradeRollbackJoined|TestUpgradeJoined' ./cmd/tw/`:
  `ok … cmd/tw 4.433s`.
- macOS, same `-run`: `ok … cmd/tw 5.816s`.
- After merging `origin/master` (#1103, no conflicts): `make lint` exit 0;
  `go test -count=1 ./cmd/tw/`: `ok … cmd/tw 91.503s`; `make test-docs`:
  all ok.

## Review follow-ups (PR #1102)

- **A failed `tw upgrade rollback` on a joined host** (restore failed, or
  `install.sh --rollback` failed): the fix said `tw restore <safety> --yes`,
  which leaves tw.json alone there and refuses a tw.json-only safety backup.
  Now (`upgradeRollbackUndo`, upgrade_joined.go):
  `cp <safety>/tw.json <state>/tw.json`, then `tw up`, after
  `tw restore <safety> --yes` when the safety backup holds the host's
  Durable Object storage (restoreHostd gave it a backup.json). Control-plane fix lines are unchanged.
  `TestUpgradeRollbackRestoreFailedFix` and `TestUpgradeRollbackInstallFailedFix`
  (`cmd/tw/upgrade_rollback_undo_test.go`) check the exact lines on both kinds
  of machine, and run the joined fix to check that it puts the state back.
- **`tw custody migrate` on a joined host** opened (so created) a store and a
  custody key in `<state>/mgmt`, even with `--dry-run`, when that dir existed
  (the supervisor created it before #1098); without it, it failed with
  `mgmt's store: unable to open database file`. It now refuses with
  `joined_host` before it opens anything, naming the command to run on the mgmt
  machine (`errJoinedCustody`, custody_joined.go). `tw custody rotate` already
  refused with the generic `errJoinedHost`, whose fix (`tw link`) doesn't work
  for custody; it now uses the same refusal. `TestCustodyJoinedHost`.
- **`snapshotDeployments`** returns nil on a joined host without asking mgmt
  (a guard; it already got nil from a client that fails fast).
- Docs: errors.md (`joined_host`, `upgrade_failed`), upgrading.md (undoing a
  joined host's rollback).

Commands (after `git fetch && git merge origin/master`), all passing:

- `make lint`: exit 0 (`check-changes: ok (no upgrade-relevant paths
  changed)`, `check-secrets: ok`).
- `go test -count=1 ./cmd/tw/`: `ok … cmd/tw 81.715s`.
- `make test-docs`: all ok (`cmd/tw 0.493s` for the doc tests).
- Not rerun: `make test`, `make e2e-tw-upgrade` (fix lines, a refusal and a
  guard; the upgrade flow is unchanged since the runs below).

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
