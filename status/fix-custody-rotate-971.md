Last update: 2026-12-12 23:30 PT. `tw custody rotate` (issue #971): file custody re-keyed in place, `tw doctor` `custody_key`, docs; origin/master merged; lint, unit tests, test-pg and e2e-multimgmt green.

# Custody-key rotation (issue #971)

Branch `fix-custody-rotate-971`, from the December 2026 audit's
control-plane pass (`security/audit-2026-12/security-mgmt.md`, follow-up
to #959). Decision (maintainer, 2026-12-13): option 1, a bounded re-seal
of every entry under a new key; old-key reads fail afterwards; `tw doctor`
reports the key's age; `docs/secrets.md` says when to run it.

## What's built

- **`mgmt/custodyrotate.go`**: `RotateFileCustody(ctx, store, dir, now,
  dryRun)`. Maps every file in `custody/secrets` to its name the way the
  migration does (`custodyCandidates`, `BackfillCustodyIndex`; an unmapped
  file is `ErrCustodyUnmapped` before any key is written), writes the new
  key beside the old one as `custody.key.new`, re-seals every entry in
  place (tmp file + rename, as `Put` writes), reads every entry back under
  the new key and fsyncs it, then renames `custody.key.new` over
  `custody.key`: that one rename retires the old key. The rotation is a
  `custody_rotate` record on the mgmt chain (counts only; new `AuditKind`
  value, `make api` run). `OpenFileCustody` refuses a custody with
  `custody.key.new` in it (`ErrCustodyRotationIncomplete`), so mgmt never
  starts on a half-rotated custody; a second run resumes (GCM
  authentication says which key each entry is under; `Present` counts the
  ones already re-sealed). A `custody.key.new` that isn't a usable key (a
  crash while it was written) is removed by the next run once every entry
  has read under the old key; if an entry reads under neither, the error
  points at the file and at a backup.
- **`cmd/tw/custody_rotate.go`**: `tw custody rotate [--dry-run]`. Refuses
  `not_up`, `remote_unsupported`, `joined_host`, `already_running` (same
  reason as migrate: mgmt binds the key when it opens custody, so an online
  rotation would seal new entries under the retired key), `custody_unmapped`
  (same text and fix as migrate), `custody_rotate_failed` (new code in
  `docs/errors.md`; says whether the rotation is unfinished). On setec
  custody it says there is no key here to rotate (setec seals its own
  store and manages that key) and exits 0. `custodyUsage` in
  `cmd/tw/custody.go` and the `custody` entry in `cmd/tw/main.go` are the
  shared-file edits; `schema/cli.schema.json` has the `custody rotate` def.
- **`cmd/tw/doctor_custody.go`**: `custody_key` check (group Storage).
  Age = time since `custody.key` was written (the install, or the last
  rotation; `tw custody rotate` replaces the file); `warn` past
  `custodyKeyMaxAgeDays = 365` (the `workerd_age` pattern); `fail` on a
  mode other users can read, a key that isn't 32 bytes, or an unfinished
  rotation; `info` on setec custody; `skip` where there is no file custody
  to check. One `run(...)` line in `doctor.go`, one meta line in
  `doctor_render.go`.
- **Docs**: `docs/secrets.md` "Rotating the custody key" (when, what it
  does, what it does not do: values unchanged, backups from before hold the
  old key, setec), `docs/errors.md` (`custody_rotate_failed`;
  `already_running` and `custody_unmapped` mention rotate),
  `docs/operations.md` (the doctor row), `docs/security-model.md`,
  `docs/postgres.md` (pointer), `security/THREAT-MODEL.md` A3,
  `security/LEDGER.md` H-release-artifact-path (in place: the remedy
  landed), `docs/cli.md` (`make cli-docs`), `changes/fix-custody-rotate-971.md`
  (`feature`, `upgrade: [protocol, cli-json]`).

## Why offline, not online

`FileCustody` builds its AEAD from `custody.key` once, in
`OpenFileCustody`, and the sealed format carries no key ID. A running
mgmt would keep sealing new entries under the old key (unreadable once it
is retired) and fail to read entries already re-sealed. So, like
`tw custody migrate`, the command needs tailworks stopped and refuses
`already_running` otherwise. An online path would need a key ID in the
sealed format and a two-key read path in mgmt; not needed for a remedy
that runs once after an incident or once a year.

## What setec custody does

Nothing here: tailworks holds no custody key for setec, which seals its
own store and manages that key. `tw custody rotate` prints that and exits
0 (`--json`: `rotated: false`, `message`); `tw doctor`'s `custody_key` is
an `info` row.

## Tests

- `mgmt.TestRotateFileCustody`: a tenant with every kind of entry (a
  workload's secrets, a never-deployed workload's secrets, a volume key, an
  object's auth key, notification and telemetry settings, a warm key and
  an OBO root key written through mgmt's indexed custody, the shared ID
  secret); dry run writes nothing; an unmapped entry is refused with no
  key written; a run interrupted after two entries (a directory where the
  third entry's tmp file goes) leaves both keys, `OpenFileCustody` refuses
  with `ErrCustodyRotationIncomplete`, the first two entries read only
  under the new key; the second run resumes (`Present == 2`), after which
  a fresh open reads every value, the custody mgmt had open and a custody
  built from the old key bytes fail on every entry (authentication, not
  `ErrNotFound`), `custody_names` still names every tenant entry,
  `LoadSharedIDSecret` works, the `custody_rotate` record has counts and
  no value; a second rotation retires the first new key in turn; an empty
  `custody.key.new` is removed by a run (a dry run only says so), and is
  not when an entry is under an unknown key.
- `cmd/tw.TestCustodyRotateCLI`: usage errors, `not_up`,
  `custody_unmapped` (key untouched), dry run, the rotation (fresh open
  reads, the old `FileCustody` fails, `tw.json` untouched, the audit
  record), an unfinished rotation (`OpenFileCustody` refuses,
  `custodyKeyCheck` fails, the next run finishes it), setec (exit 0, key
  untouched).
- `cmd/tw.TestDoctorCustodyKey`: skip/info cases, the age table (0, 1, 90,
  365 ok; 366, 900 warn with the rotate fix), clock behind the key, the
  summary fact, 0644 key, 16-byte key, unfinished rotation.
- `cmd/tw.TestSubcommandHelp` updated (`custody: migrate, rotate`);
  `cliSurface` has `custody rotate` (`TestCLIJSONContract`).

## Commands run

On the tree with origin/master merged (7069d53e, #1057–#1059 landed while
the branch was open; no conflicts, `make api` and `make cli-docs` fresh):

```
$ make lint
...
check-changes: ok (needs: cli-json protocol; found in changes/fix-custody-rotate-971.md)
...
bin/lint/govulncheck ./...
No vulnerabilities found.
...
go vet -tags e2emultimgmt ./e2e/multimgmt/...
check-secrets-test: ok (11 fixtures)
check-secrets: ok
exit=0

$ go test -count=1 ./mgmt/ ./cmd/tw/
ok  	github.com/rosskukulinski/tailworks/mgmt	31.214s
ok  	github.com/rosskukulinski/tailworks/cmd/tw	29.603s
exit=0
```

The secrets table is store code, so `make test-pg` (on commit e401af05,
before the merge; the merge touched no store code), and custody is shared
across replicas, so `make e2e-multimgmt` (on the merged tree):

```
$ TW_TEST_PG_NAME=tw-test-pg-971 make test-pg
sh scripts/test-pg.sh "orbstack" ""
--- PASS: TestMigrateFileCustodyToSetec (5.36s)
--- PASS: TestCheckStorePostgres (0.03s)
...
ok  	github.com/rosskukulinski/tailworks/mgmt	117.508s
...
ok  	github.com/rosskukulinski/tailworks/mgmt	152.270s
full log: /tmp/tw-test-pg-971.log
exit=0
(129 `--- PASS`, 0 `--- FAIL` in the full log)

$ TW_MM_PG_NAME=tw-mm-pg-971 TW_MM_PG_PORT=55471 make e2e-multimgmt
e2e-multimgmt: TW_MM_SEED=1; rerun one scenario with make e2e-multimgmt TW_MM_SEED=1 MM_RUN=TestMM_<id>
--- PASS: TestMM_S2_RandomKills (110.61s)
--- PASS: TestMM_S3_StallLongerThanLease (99.81s)
--- PASS: TestMM_S4_PostgresPartitionOneReplica (101.96s)
--- PASS: TestMM_S5_PostgresRestart (102.64s)
--- PASS: TestMM_S6_SlowPostgresOneReplica (70.69s)
--- PASS: TestMM_S1_RollingRestart (108.29s)
--- PASS: TestMM_S7a_SimultaneousColdStart (105.79s)
--- PASS: TestMM_S8_ClockSkew (104.99s)
--- PASS: TestMM_S9_HotTenant (114.64s)
--- PASS: TestMM_S10_KillStorm (110.36s)
--- PASS: TestMM_Soak (122.22s)
--- PASS: TestMM_H01_StartupAdvisoryLock (11.12s)
--- PASS: TestMM_H02_DoubleMint (17.24s)
--- PASS: TestMM_H03_ThrottlePerReplica (44.54s)
--- PASS: TestMM_H04_SpawnBudgetRace (6.87s)
--- PASS: TestMM_H06_KillPushAcrossReplicas (4.33s)
--- PASS: TestMM_H07_DeviceDeleteLostOnCrash (29.21s)
--- PASS: TestMM_H08_DeploymentStatusPerReplica (6.27s)
--- PASS: TestMM_H11_FileCustodyPerReplica (5.59s)
--- PASS: TestMM_H13_OBORootKeyDiverges (10.52s)
--- PASS: TestMM_H14_ConcurrentSameNameCreate (11.85s)
--- PASS: TestMM_H16_TenantQuotaRace (22.05s)
--- PASS: TestMM_H24_SecretWritesAcrossReplicas (17.44s)
--- PASS: TestMMI3Check (0.00s)
--- PASS: TestMM_S11_HostFailover (62.22s)
--- PASS: TestMM_S12_SmartPlacement (8.83s)
ok  	github.com/rosskukulinski/tailworks/e2e/multimgmt	1410.361s
exit=0
```

The first `make lint` and `go test -count=1 ./mgmt/ ./cmd/tw/` ran on
e401af05 too (exit 0; mgmt 43.275s, cmd/tw 58.482s).

## Not run

`make e2e-multimgmt` exercises setec custody across replicas (the harness
runs every replica on a fake setec); a rotation there is a no-op by
design, and file custody is single-replica (`TestMM_H11_FileCustodyPerReplica`),
so the suite is a regression check, not a test of the rotation. The suites
that need a real tailnet, KVM or a Mac's virtualization are not relevant to
this change.
