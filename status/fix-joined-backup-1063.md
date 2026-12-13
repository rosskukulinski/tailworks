Last update: 2026-12-13 09:24 PT. `tw backup` / `tw restore` on a joined host (issue #1063): `"store": "none"`, `hostd/` only, no restore fence; origin/master merged; lint, unit tests, test-docs, make test, e2e-tw-upgrade and e2e-upgrade green.

# tw backup and tw restore on a joined host (issue #1063)

Branch `fix-joined-backup-1063`, an `agent-ready` bug from the December
2026 audit (found while documenting #905). A host joined with
`tw up --join` has no control plane, but `tw backup` described one
(`"store": "sqlite"`, every migration pending, an empty `mgmt/mgmt.db`
created in the backup by `mgmt.CheckSchema`, "it holds the custody key"),
and `tw restore` of that backup copied the empty store into the state dir
and failed at the restore fence (`restore_failed`: no such table
`leases`).

## What's built

- **`cmd/tw/backup_joined.go`** (new): a joined host's backup is the hostd
  part of `tw backup` (`backupHostd`, so the same consistent DO copies and
  R2 blob passes) around a copy of `tw.json`, with no `mgmt/`.
  `backup.json` says `"store": "none"` and `"custody": "none"` (the
  issue's spelling; custody is mgmt's too), no `schema`, and its
  `notIncluded` says the control plane is backed up on the mgmt machine
  (with the join URL when tw.json has it) instead of listing
  `mgmt/registry`. The output has no custody/node-key line and gives the
  host's restore hint. `tw backup --hostd=false` is refused there
  (`bad_request`: it would copy nothing).
- **`tw restore` on a joined host** (`restoreJoined`): restores `hostd/`
  only, through `restoreHostd` (what it replaces moves to
  `<state>/backups/<time>-before-restore`, whose manifest says `"none"`, so
  it restores the same way), leaves `tw.json` and the node state alone,
  runs no fence, exits 0. The confirmation question says it replaces the
  host's DO storage and R2 bytes (not "this install's control plane").
- **Which backup is a joined host's**: `backup.json` says `"none"`, *or*
  the backup's `tw.json` says mode `"joined"` (a control plane's never
  does). The second catches what an older tw took on a joined host: the
  misleading backup this issue is about (restores on the joined host;
  refused on the mgmt machine, where it would have replaced the real store
  with an empty one and tw.json with the host's) and a `tw upgrade`
  backup taken there (tw.json only: refused, "nothing to restore").
- **Refusals** (`bad_request`): a control-plane backup on a joined host
  ("restore it on the mgmt machine"); a joined host's backup on a control
  plane, or on a state dir that isn't set up (fix: restore it on the
  joined host, or join this machine first). Nothing in the state dir moves
  before a refusal.
- **`mgmt.CheckSchema`** stats a SQLite store first and returns the
  not-exist error instead of creating an empty file
  (`TestCheckSchemaMissingStore`). Callers: `tw backup` (the copy in the
  backup), `tw upgrade` (before/after the install; errors ignored there),
  `tw upgrade rollback` (already checks the file first), `tw up`'s
  Postgres switch (Postgres DSN, unaffected), `tw-mgmt migrate --check`
  (a missing SQLite store is now an error, not "every migration pending"
  plus a new empty file).
- **`tw upgrade` on a joined host**: `backupMgmtTo` is unchanged and still
  takes its pre-install backup there (an empty `mgmt/` and `tw.json`);
  rollback's `restoreMgmt` puts `tw.json` back and skips the fence (no
  `mgmt.db`). The `CheckSchema` change means its pre-install schema check
  can no longer leave an empty `<state>/mgmt/mgmt.db` on the host.
- Shared files: `cmd/tw/main.go` one line (the `restore` help: on a joined
  host it puts DO storage and R2 bytes back, no fence); `cmd/tw/backup.go`
  (calls into backup_joined.go); `cmd/tw/backup_hostd.go` (safety
  manifest's store/custody via `storeOfState`/`custodyOfState`);
  `schema/cli.schema.json` (`"none"` in the `backup` and `restore` store
  and custody enums); `changes/fix-joined-backup-1063.md` (`fix`,
  `cli-json`).
- Docs: INSTALL.md "Several hosts" drops the by-hand paragraph and says
  `tw restore` takes a joined host's backup (what it moves, no fence,
  the refusals); hosts.md says `tw backup`/`tw restore` work on the joined
  host; ADR-012's 2026-12-13 amendment says the backup goes back with
  `tw restore` (by hand until #1063); `docs/cli.md` regenerated
  (`make cli-docs`).
- **`TestBackupRestoreJoinedHost`** (`cmd/tw/backup_joined_test.go`):
  backup on a joined state dir (one DO database and one plain file):
  manifest `store`/`custody` `"none"`, no `schema`, no `mgmt/`, no custody
  line, `--json` valid against the schema, `--hostd=false` refused;
  restore after changes puts the backup's DO storage back, exits 0, no
  fence, no `<state>/mgmt`, tw.json untouched; the safety backup restores
  the other way (`--json` valid); a control-plane backup and a tw upgrade
  backup are refused there with nothing moved; the host's backup (and an
  older tw's "sqlite" one) is refused on a control plane and on a state
  dir that isn't set up; the older tw's backup restores on the joined
  host; an empty joined host's backup (no `hostd/`) backs up and restores.

## Reproduction (issue's setup): master vs this branch

State dir: `tw.json` = `{"mode":"joined","hostID":"h-joined"}` and an empty
`hostd/tenants/t1/workloads/app/do`; `TW_STATE_DIR` set; `tw backup`, then
`tw restore <backup> --yes`. Both binaries built with `go build ./cmd/tw`
(hence `tw dev`).

### origin/master (fa7477a6): the bug

```text
$ tw --version
tw dev (darwin/arm64, go1.27.5) · workerd 1.20261208.1 · esbuild 0.28.2 (built in)
$ cat $TW_STATE_DIR/tw.json
{"mode":"joined","hostID":"h-joined"}
$ tw backup --out /tmp/fjb1063/master/bk
✓ backup   /tmp/fjb1063/master/bk (5.5 KiB; store sqlite, custody file)
✓ hostd    DO storage of 1 workload(s) (0 databases), 0 R2 blob(s) (0 B)
  it holds the custody key and mgmt's node key: keep it like a secret
  not included: /tmp/fjb1063/master/state/hostd node state, logs and objects.json (tw restore leaves this host's copy in place)
  not included: /tmp/fjb1063/master/state/mgmt/registry (container image blobs: copy it separately if you deploy container images)
  restore: tw down && tw restore /tmp/fjb1063/master/bk && tw up
[exit 0]
$ (cd /tmp/fjb1063/master/bk && find . | sort)
.
./backup.json
./hostd
./hostd/tenants
./hostd/tenants/t1
./hostd/tenants/t1/workloads
./hostd/tenants/t1/workloads/app
./hostd/tenants/t1/workloads/app/do
./mgmt
./mgmt/mgmt.db
./tw.json
$ cat /tmp/fjb1063/master/bk/backup.json
{
  "v": 1,
  "version": "dev",
  "createdAt": "2026-12-13T16:45:29Z",
  "stateDir": "/tmp/fjb1063/master/state",
  "store": "sqlite",
  "custody": "file",
  "schema": {
    "latest": "202612132100_audit_ingest",
    "applied": "",
    "pending": [
      "202611151900_host_versions",
      "202611152000_releases_upgrades",
      "202611152330_deploy_history",
      "202611152337_public_names",
      "202611161200_tenant_owner_tag_name_prefix",
      "202611180234_tenant_purge",
      "202611211922_store_degraded",
      "202611212130_tenant_storage_quotas",
      "202611212131_audit_checkpoints",
      "202611251900_audit_workload",
      "202611291200_lease_since",
      "202611291200_workload_cron_last",
      "202611301640_deployment_do_replication",
      "202612110300_store_retire",
      "202612110600_store_journal_purged",
      "202612110800_store_rejournal",
      "202612121200_workload_purges",
      "202612121500_host_workloads",
      "202612130000_do_storage_purges",
      "202612130323_heartbeat_indexes",
      "202612131700_objects_status_created",
      "202612132100_audit_ingest"
    ]
  },
  "hostd": {
    "workloads": [
      "t1/app"
    ],
    "databases": 0,
    "files": 0,
    "r2Blobs": 0,
    "r2Bytes": 0
  },
  "notIncluded": [
    "/tmp/fjb1063/master/state/hostd node state, logs and objects.json (tw restore leaves this host's copy in place)",
    "/tmp/fjb1063/master/state/mgmt/registry (container image blobs: copy it separately if you deploy container images)"
  ]
}
$ tw restore /tmp/fjb1063/master/bk --yes
error [restore_failed]: restore fence: SQL logic error: no such table: leases (1)
  https://github.com/rosskukulinski/tailworks/blob/master/docs/errors.md#restore_failed
[exit 1]
$ (cd $TW_STATE_DIR && find . -not -path './backups/*/*' | sort)
.
./backups
./backups/20261213T164529Z-before-restore
./hostd
./hostd/tenants
./hostd/tenants/t1
./hostd/tenants/t1/workloads
./hostd/tenants/t1/workloads/app
./hostd/tenants/t1/workloads/app/do
./mgmt
./mgmt/mgmt.db
./tw.json
```

### This branch: fixed

```text
$ tw --version
tw dev (darwin/arm64, go1.27.5) · workerd 1.20261208.1 · esbuild 0.28.2 (built in)
$ cat $TW_STATE_DIR/tw.json
{"mode":"joined","hostID":"h-joined"}
$ tw backup --out /tmp/fjb1063/branch/bk
✓ backup   /tmp/fjb1063/branch/bk (560 B; a joined host: Durable Object storage and R2 bytes, no control plane)
✓ hostd    DO storage of 1 workload(s) (0 databases), 0 R2 blob(s) (0 B)
  not included: /tmp/fjb1063/branch/state/hostd node state, logs and objects.json (tw restore leaves this host's copy in place)
  not included: the control plane (mgmt's store, custody and node state): tw backup on the mgmt machine
  restore, on this host: tw down && tw restore /tmp/fjb1063/branch/bk && tw up
[exit 0]
$ (cd /tmp/fjb1063/branch/bk && find . | sort)
.
./backup.json
./hostd
./hostd/tenants
./hostd/tenants/t1
./hostd/tenants/t1/workloads
./hostd/tenants/t1/workloads/app
./hostd/tenants/t1/workloads/app/do
./tw.json
$ cat /tmp/fjb1063/branch/bk/backup.json
{
  "v": 1,
  "version": "dev",
  "createdAt": "2026-12-13T16:50:42Z",
  "stateDir": "/tmp/fjb1063/branch/state",
  "store": "none",
  "custody": "none",
  "hostd": {
    "workloads": [
      "t1/app"
    ],
    "databases": 0,
    "files": 0,
    "r2Blobs": 0,
    "r2Bytes": 0
  },
  "notIncluded": [
    "/tmp/fjb1063/branch/state/hostd node state, logs and objects.json (tw restore leaves this host's copy in place)",
    "the control plane (mgmt's store, custody and node state): tw backup on the mgmt machine"
  ]
}
$ tw restore /tmp/fjb1063/branch/bk --yes
✓ restore  /tmp/fjb1063/branch/bk → /tmp/fjb1063/branch/state
✓ hostd    Durable Object storage and R2 bytes as of the backup (tw.json and this host's node state stay)
  the state it replaced: /tmp/fjb1063/branch/state/backups/20261213T165042Z-before-restore
  no restore fence here: the leases are in mgmt's store, on the mgmt machine
  next: tw up
[exit 0]
$ (cd $TW_STATE_DIR && find . -not -path './backups/*/*' | sort)
.
./backups
./backups/20261213T165042Z-before-restore
./hostd
./hostd/tenants
./hostd/tenants/t1
./hostd/tenants/t1/workloads
./hostd/tenants/t1/workloads/app
./hostd/tenants/t1/workloads/app/do
./tw.json
```

### This branch: refusals, and the backup master's tw took above

```text
# a control-plane backup on the joined host
$ tw restore /tmp/fjb1063/cross/cp --yes --state-dir /tmp/fjb1063/cross/joined
error [bad_request]: /tmp/fjb1063/cross/cp is a control-plane backup (store sqlite), and this machine is a joined host (tw up --join) with no mgmt to restore it into
  fix: restore it on the mgmt machine: tw down && tw restore /tmp/fjb1063/cross/cp --yes && tw up
    this host's own backup (its Durable Object storage and R2 bytes): tw backup, here
  https://github.com/rosskukulinski/tailworks/blob/master/docs/errors.md#bad_request
[exit 1]
# this host's backup (tw backup with this tw) on a mgmt machine
$ tw restore /tmp/fjb1063/cross/bk --yes --state-dir /tmp/fjb1063/cross/mgmt
error [bad_request]: /tmp/fjb1063/cross/bk is a joined host's backup (its Durable Object storage and R2 bytes; no control plane), and this machine is a control plane (mgmt runs here)
  fix: restore it on the joined host it came from: tw down && tw restore /tmp/fjb1063/cross/bk --yes && tw up
  https://github.com/rosskukulinski/tailworks/blob/master/docs/errors.md#bad_request
[exit 1]
$ tw restore /tmp/fjb1063/cross/bk --yes --state-dir /tmp/fjb1063/cross/new   (a machine not set up)
error [bad_request]: /tmp/fjb1063/cross/bk is a joined host's backup (its Durable Object storage and R2 bytes; no control plane), and tw is not set up in /tmp/fjb1063/cross/new
  fix: restore it on the joined host it came from: tw down && tw restore /tmp/fjb1063/cross/bk --yes && tw up
    or join this machine first (tw up --join <host-id>.join.env, from tw host add on the mgmt machine), then: tw down && tw restore /tmp/fjb1063/cross/bk --yes && tw up
  https://github.com/rosskukulinski/tailworks/blob/master/docs/errors.md#bad_request
[exit 1]
# the backup master's tw took on a joined host (store sqlite, empty mgmt/mgmt.db), on a mgmt machine and on the joined host
$ tw restore /tmp/fjb1063/master/bk --yes --state-dir /tmp/fjb1063/cross/mgmt
error [bad_request]: /tmp/fjb1063/master/bk is a joined host's backup (its Durable Object storage and R2 bytes; no control plane), and this machine is a control plane (mgmt runs here)
  fix: restore it on the joined host it came from: tw down && tw restore /tmp/fjb1063/master/bk --yes && tw up
  https://github.com/rosskukulinski/tailworks/blob/master/docs/errors.md#bad_request
[exit 1]
$ tw restore /tmp/fjb1063/master/bk --yes --state-dir /tmp/fjb1063/cross/joined
✓ restore  /tmp/fjb1063/master/bk → /tmp/fjb1063/cross/joined
✓ hostd    Durable Object storage and R2 bytes as of the backup (tw.json and this host's node state stay)
  the state it replaced: /tmp/fjb1063/cross/joined/backups/20261213T165043Z-before-restore
  no restore fence here: the leases are in mgmt's store, on the mgmt machine
  next: tw up
[exit 0]
$ ls /tmp/fjb1063/cross/joined /tmp/fjb1063/cross/mgmt
/tmp/fjb1063/cross/joined:
backups
hostd
tw.json

/tmp/fjb1063/cross/mgmt:
mgmt
tw.json
# --hostd=false on the joined host
$ tw backup --hostd=false --state-dir /tmp/fjb1063/cross/joined
error [bad_request]: --hostd=false leaves nothing to back up on a joined host: its state is its Durable Object storage and R2 bytes, and the control plane is on the mgmt machine
  fix: tw backup   (without --hostd=false)
  https://github.com/rosskukulinski/tailworks/blob/master/docs/errors.md#bad_request
[exit 1]
```

## Tests

Run on this branch after merging origin/master (`fa7477a6`; master had not
moved when the PR was opened), 2026-12-13, macOS arm64, Go 1.27.5. Each
`make` suite started only with the 1-minute load average at or under 16.

- `make lint` (run again on the final code): exit 0. Tail (and the
  changes-check line):

  ```text
  check-changes: ok (needs: cli-json; found in changes/fix-joined-backup-1063.md)
  …
  go vet -tags e2equeues ./e2e/queues/...
  go vet -tags e2eobs ./e2e/observability/...
  go vet -tags e2emultimgmt ./e2e/multimgmt/...
  check-secrets-test: ok (11 fixtures)
  check-secrets: ok
  ```

- `make cli-docs`: rewrote `docs/cli.md` (the `tw restore` help line);
  committed.

  ```text
  TW_UPDATE_CLI_DOCS=1 go test ./cmd/tw -run '^TestCLIReferenceUpToDate$' -count=1
  ok  	github.com/rosskukulinski/tailworks/cmd/tw	0.441s
  ```

- `go test -count=1 ./cmd/tw/ ./mgmt/`:

  ```text
  ok  	github.com/rosskukulinski/tailworks/cmd/tw	93.689s
  ok  	github.com/rosskukulinski/tailworks/mgmt	24.229s
  ```

- `make test-docs` (INSTALL.md, hosts.md and ADR-012 changed): exit 0.

  ```text
  ok  	github.com/rosskukulinski/tailworks/docs	0.333s
  ok  	github.com/rosskukulinski/tailworks/agent	0.132s
  ok  	github.com/rosskukulinski/tailworks/internal/catalog	0.189s
  ok  	github.com/rosskukulinski/tailworks/internal/compatdoc	1.322s
  go test -count=1 -run 'CLIReference|DesignDocs|DocsNameRealCommands|DocRefCheck|DocPolicySnippets|Skill' ./cmd/tw/
  ok  	github.com/rosskukulinski/tailworks/cmd/tw	0.457s
  ```

- `make e2e-tw-upgrade` (`backupMgmtTo` is unchanged, but `tw upgrade`
  calls `mgmt.CheckSchema` around its backup, and a joined host's upgrade
  is in this suite): exit 0.

  ```text
  --- PASS: TestJoinedHostFleetUpgrade (45.82s)
  --- PASS: TestTwUpgradeSingleMachine (84.83s)
  --- PASS: TestUpDownBudget (6.59s)
  PASS
  ok  	github.com/rosskukulinski/tailworks/e2e/twupgrade	137.516s
  ```

- `make e2e-upgrade` (`make changes-check` calls `schema/cli.schema.json`
  upgrade-relevant): exit 0.

  ```text
  upgrade-from: upgrading from v0.8.0, the newest published release
      upgrade_test.go:360: upgraded 0.8.0 → 0.9.0: DO storage, node identity and the store survived
  --- PASS: TestUpgradePreviousToCandidate (72.07s)
  PASS
  ok  	github.com/rosskukulinski/tailworks/e2e/upgrade	72.338s
  ```

- `make test`: exit 0: 76 Go packages ok, none failed; the Node suites
  report `fail 0`. The changed packages' lines:

  ```text
  ok  	github.com/rosskukulinski/tailworks/cmd/tw	128.203s
  ok  	github.com/rosskukulinski/tailworks/mgmt	167.398s
  ```

Not run: `make test-pg` locally (needs Docker): `mgmt/migrations.go`
changed, but only on the SQLite path (`CheckSchema` skips the new stat
for a Postgres DSN), and CI runs `test-pg` on the PR. The other suites in
AGENTS.md's table don't apply (no store schema or migration, placement,
workerd, locks, Queues, observability, templates, wrangler, compat,
install, npm CLI or demo change). No suite restores a
joined host's backup on a live joined host; `TestBackupRestoreJoinedHost`
covers the command on a joined state dir.

## Gaps and notes

- A `tw upgrade` backup on a joined host holds only `tw.json` (and an
  empty `mgmt/`); `tw restore` refuses it there ("nothing to restore").
  `tw upgrade`'s own rollback still puts that `tw.json` back. Its failure
  hint "tw down; tw restore <backup> --yes; tw up" (rollback failed after
  the release went back) leads to that refusal on a joined host, which
  says why; not changed here.
- `tw upgrade rollback --restore` (or with a backup dir) on a joined host,
  by reading the code, not run: its upgrade backup has no `backup.json`
  and no `mgmt.db`, so `upgradeRollbackRestore` takes it for a Postgres
  install's, creates an empty `<state>/mgmt`, puts `tw.json` back and
  ends with the Postgres `pg_restore` / `restore-fence` steps. The default
  rollback there is binary-only (`upgradeRollbackNeedsRestore` sees no
  store), so it takes `--restore` to get there. Outside this issue's
  scope (`tw backup`, `tw restore`, `tw upgrade`'s backup); not changed.
- `tw restore` doesn't check that a joined host's backup came from the
  same host ID (INSTALL.md: restore on the same machine, or on one that
  takes its place, as for a control plane).
- No e2e restores a joined host's backup on a live joined host; the unit
  test covers the command, and `e2e-tw-upgrade`'s joined-host case covers
  the upgrade path.
