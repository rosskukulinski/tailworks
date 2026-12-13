Last update: 2026-12-13 10:22 PT. `tw upgrade rollback --restore` on a joined host (issue #1086): puts back `tw.json` (and a `tw backup`'s `hostd/`), no `mgmt/`, no fence, no Postgres steps, `"store": "none"`; origin/master merged; lint, test, test-docs, e2e-tw-upgrade and e2e-upgrade green.

# tw upgrade rollback on a joined host (issue #1086)

Branch `fix-rollback-joined-1086`, an `agent-ready` bug from the December
2026 audit (found while fixing #1063, PR #1085). On a host joined with
`tw up --join`, `tw upgrade rollback --restore` read the host's
`tw upgrade` backup (tw.json and an empty `mgmt/`, no `backup.json`) as a
Postgres install's: it created an empty `<state>/mgmt`, ran `restoreMgmt`,
printed `pg_restore …` / `tw-mgmt restore-fence …` as next steps and
returned without starting tailworks again. A `tw backup` of the joined
host (no `mgmt/`) was refused as "not a tw backup".

## What's built

- **`cmd/tw/upgrade_rollback_joined.go`** (new), reusing `joinedBackup` /
  `joinedConfigAt` / `stateIsJoined` / `storeNone` from #1085's
  `backup_joined.go`:
  - `upgradeRollbackFitsJoined`: a joined host takes a joined host's backup
    only (its `tw.json` says mode joined, or `backup.json` says store none);
    a joined host's backup is refused on a state dir that isn't a joined
    host, a control plane's on a joined host (`bad_request`, before
    anything changes).
  - `upgradeRollbackKeepJoined`: the state kept first is `tw.json` in
    `<state>/backups/<time>-before-rollback` (no `mgmt/`); the `hostd/`
    data a restore replaces moves there too (`restoreHostd`, whose
    manifest then says store none, so `tw restore` takes it back).
  - `upgradeRollbackRestoreJoined`: puts back the backup's `hostd/` when it
    holds one, then `tw.json` (atomic `copyFile`); no `<state>/mgmt`, no
    restore fence. `res.Store` is `none`, so no Postgres `next` steps, and
    tailworks is started again and health-checked (`waitJoinedHealthy`).
  - The confirmation text and the last output line say what goes back on
    a joined host (tw.json, DO storage and R2 bytes) instead of mgmt's
    store, custody and lease epochs.
  - `--restore` with no backup of the previous release: a joined-host
    message (a fleet upgrade run takes no backup; the binaries alone, or
    name a `tw backup`).
- **`cmd/tw/upgrade_rollback.go`**: `upgradeRollbackManifest` (the
  manifest read moved out of `upgradeRollbackRestore`) and
  `upgradeRollbackFits` (which backup fits this state dir) are used both
  for the search of `<state>/backups/<time>-<prev>` and for a named backup
  dir; `upgradeRollbackNeedsRestore` returns "" on a joined host (no store
  to ask). Side effect on a control plane: a `backup.json` this tw can't
  read is now refused before tailworks stops (it used to fail after), and
  the search skips a joined host's backup.
- **`schema/cli.schema.json`**: `upgrade rollback`'s `store` enum gains
  `none`; `changes/fix-rollback-joined-1086.md` (`kind: fix`,
  `upgrade: [cli-json]`).
- **`docs/upgrading.md`** "Roll back": a bullet for joined hosts.

## Tests

- `cmd/tw/upgrade_rollback_joined_test.go`:
  - `TestUpgradeRollbackRestoreJoinedHost` (text and `--json`): a joined
    state dir and its `tw upgrade` backup; `--restore` puts `tw.json`
    back, creates no `<state>/mgmt`, keeps the replaced `tw.json` (no
    `mgmt/`), and neither output names `pg_restore`, `restore-fence`,
    Postgres or a fence; `--json` has `"store": "none"`, no `next`, no
    `restoreGeneration`, and matches the schema. The confirmation (no
    `--yes`) talks about the joined host, not mgmt's store.
  - `TestUpgradeRollbackJoinedHost`: binary only (no store consulted, even
    with a leftover empty `mgmt/mgmt.db`; `tw.json` kept and untouched); a
    `tw backup` of the host named (its DO storage and `tw.json` go back,
    the replaced DO storage lands in the safety backup with a store-none
    manifest); refusals with nothing changed: no backup of 0.4.0, a
    control-plane backup on the joined host, the joined host's `tw upgrade`
    backup and `tw backup` on a control plane; the control plane's search
    skips a joined host's backup in its `backups/`.
  - Both fail on master (checked in a throwaway worktree): Postgres steps
    in `--json`, the `tw backup` refused, the Postgres-worded question.
- `e2e/twupgrade/join_test.go` `TestJoinedHostFleetUpgrade`: B takes
  `tw backup` before the fleet run; after the run and restart,
  `tw upgrade rollback <that backup> --yes --json` on B: mode restore,
  store none, health ok, no `next`, `tw.json` kept, no `mgmt/` in the
  safety backup and no `mgmt/mgmt.db` in B's state; VERSION back, mgmt
  sees h2 re-register at VERSION, `tw status` healthy.

Results (this branch with origin/master 795c4fa4 merged, macOS arm64,
load under 16 for each suite):

- `make lint`: ok (check-changes: needs cli-json, found in
  `changes/fix-rollback-joined-1086.md`; staticcheck; govulncheck: no
  vulnerabilities; every e2e tag vets; check-secrets ok).
- `make test`: exit 0 (76 Go packages ok, `cmd/tw` 205 s under -race;
  npm and node tests pass).
- `make test-docs`: ok.
- `make e2e-tw-upgrade`: ok, 113 s. `TestJoinedHostFleetUpgrade` 35 s
  ("✓ tw upgrade rollback 0.9.1 → 0.9.0 on the joined host, store none,
  in 2s"), `TestTwUpgradeSingleMachine` 74 s, `TestUpDownBudget` 3 s.
- `make e2e-upgrade` (changes-check calls `cli-json` upgrade-relevant):
  ok, from v0.8.0, `TestUpgradePreviousToCandidate` 36 s.

## Not done / found

- `tw upgrade --plan` on a joined host still lists "back up
  `<state>/mgmt` (store + custody)" and "restore the store" among its
  steps; `tw upgrade`'s own backup there still gets an empty `mgmt/`.
  Harmless (the rollback now ignores it), not changed here.
- The failure hints after a joined host's restart (`tw logs --component
  mgmt`) name mgmt's log; the host's is `--component hostd`.
