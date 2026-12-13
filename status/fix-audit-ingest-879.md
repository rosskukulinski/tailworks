Last update: 2026-12-13 PT. Issue #879 implemented (lenient but annotated); every suite green on the merged tree; PR open.

# fix-audit-ingest-879: audit ingest annotates stale `servedBy`, clamps host `ts`

Issue [#879](https://github.com/rosskukulinski/tailworks/issues/879)
(December 2026 audit, workstream security-mgmt, finding SM-04; LEDGER
`H-audit-servedby`). Maintainer decision (2026-12-13): keep a record whose
`servedBy` is not the current assignment but annotate it; clamp a
host-supplied `ts` to a window around mgmt's store clock; strict rejection
is revisited with the retention design.

## What was built

- **`mgmt/audit_ingest_checks.go`** (new): `auditIngestChecks`, run once per
  `IngestAudit` batch (store clock read once, one deployment lookup per
  workload). For each stored record it returns the `ts` to index it under
  and mgmt's note, `AuditIngest`:
  - `servedByStale: true` + `assignedTo`: the host was not assigned the
    object's workload when the record arrived and had not been for
    `AuditTSPast`: the workload's newest deployment is another host's and
    older than that (a move), or the host's own and stopped longer ago than
    that (an undeploy). `assignedTo` is the host holding it now, absent when
    undeployed. Within `AuditTSPast` of the move the old host's trailing
    records carry no note (they are in flight when a workload moves).
  - `tsOriginal` + `tsClamp` (`past` | `future` | `invalid`): the record's
    own `ts` was more than `AuditTSPast` behind the store clock, more than
    `AuditTSFuture` ahead, or not an RFC 3339 time; the record is indexed at
    the window's edge (the store clock when invalid) and the host's value is
    kept in the note (`raw.ts` has it too, as signed).
  - Window: `AuditTSPast = 60 s` (relation `≥ NamespaceLeaseTTL +
    FenceMargin`: a host that kept its lease through a blip delivers records
    that old legitimately, plus the host-to-mgmt clock allowance),
    `AuditTSFuture = 5 s` (`≥ FenceMargin`). Asserted in
    `TestTimingRelations`; row added to ADR-028 "Timing relations".
- **Storage:** `ingest TEXT NOT NULL DEFAULT ''` column on `audit`
  (migration `202612132100_audit_ingest.sql`, expand-only, both dialects, the
  house style of every other `audit` column), written with the row, JSON of
  `AuditIngest` or `''`. It is mgmt's, like `seq` and `chain`:
  outside the hashed body, so `VerifyChain` is unchanged and chains verify
  with or without it; `raw` keeps the record exactly as the host signed it.
  `IngestAudit` (`mgmt/service.go`) gained one call and two fields;
  `appendAuditTx`/`listAudit` (`mgmt/sqlstore.go`) the column.
- **Surface:** `AuditRecord.ingest` (readOnly) and schema `AuditIngest` in
  `api/openapi.yaml` (`make api` regenerated the Go types and
  `docs/contracts/mgmt-api.md`); `tw audit --json` carries `ingest`
  (`schema/cli.schema.json`), the text view and the console append `⚠ …`
  via `internal/auditfmt.IngestNote` (shared wording). `docs/security-model.md`
  "Host records mgmt annotates" documents it for readers.
- **Not changed:** what ingest refuses (`bad_host_sig`, `audit_object_foreign`,
  chain linking) and the hash-chain rules. hostd is untouched. Records with
  an unknown object (purged after an undeploy) get no `servedBy` note, as
  before they got no `servedBy` check.
- `security/LEDGER.md` row `H-audit-servedby` → **fixed** (in place).
  `changes/fix-audit-ingest-879.md`: `kind: security`,
  `upgrade: [schema-expand, protocol, cli-json]` (the lead's brief guessed
  `[]`; `scripts/check-changes.sh` requires all three for the migration, the
  spec change and the CLI schema change).

## Tests added

- `mgmt.TestAPIAuditIngestStaleServedBy`: h1 serves the workload (no note);
  a `replace`+`forceTakeover` move to h2, h1's trailing record within the
  grace (no note); store clock +61 s: h1's record is noted
  `{servedByStale, assignedTo: h2}`, h2's is not; undeploy, +61 s: h1's
  record noted `{servedByStale}`; both chains keep every record and
  verify. Decisions on the store clock (`SetClock`), no sleeps.
- `mgmt.TestAPIAuditIngestClampsTS`: in-window, both window edges
  (untouched), an hour past (`past`), an hour ahead (`future`), `"yesterday"`
  (`invalid`); indexed `ts`, note and untouched `raw.ts` checked; `since=`
  finds the clamped record at its indexed time.
- `mgmt.TestAuditTSOriginal` (the 64-char cap, rune-safe);
  `mgmt.TestTimingRelations` (the two relations).
- Test names match `scripts/test-pg.sh`'s `-run` groups (`Audit`, `API`), so
  `make test-pg` runs them against Postgres too.

## Verification

All runs on mini (18 cores, Docker via OrbStack), branch at the commit the
PR carries; `PATH` prefixed with Go 1.27.5. Verbatim tails.

### `make lint` (pass)

```
go vet -tags e2equeues ./e2e/queues/...
go vet -tags e2eobs ./e2e/observability/...
go vet -tags e2emultimgmt ./e2e/multimgmt/...
check-secrets-test: ok (11 fixtures)
check-secrets: ok
```

(`api-check` compares the generated files to HEAD, so it needs the
regeneration committed first; `scripts/check-changes.sh`: `ok (needs:
cli-json protocol schema-expand or schema-contract; found in
changes/fix-audit-ingest-879.md)`.)

### `go test -count=1 ./mgmt/ ./cmd/tw/` (pass)

```
ok  	github.com/rosskukulinski/tailworks/mgmt	37.106s
ok  	github.com/rosskukulinski/tailworks/cmd/tw	38.153s
exit=0
```

### `make e2e-multimgmt` (`TW_MM_PG_NAME=tw-mm-pg-879 TW_MM_PG_PORT=55463`, seed 1)

Full run, 1308 s: every scenario, H-regression and invariant passed except
`TestMM_S2_RandomKills`, which failed on the harness, not on an invariant:

```
--- FAIL: TestMM_S2_RandomKills (93.59s)
--- PASS: TestMM_S3_StallLongerThanLease (112.03s)
--- PASS: TestMM_S4_PostgresPartitionOneReplica (95.05s)
--- PASS: TestMM_S5_PostgresRestart (85.08s)
--- PASS: TestMM_S6_SlowPostgresOneReplica (101.27s)
--- PASS: TestMM_S1_RollingRestart (109.32s)
--- PASS: TestMM_S7a_SimultaneousColdStart (125.36s)
--- PASS: TestMM_S8_ClockSkew (98.14s)
--- PASS: TestMM_S9_HotTenant (93.26s)
--- PASS: TestMM_S10_KillStorm (107.73s)
--- PASS: TestMM_Soak (96.17s)
--- PASS: TestMM_H01_StartupAdvisoryLock (5.43s)
--- PASS: TestMM_H02_DoubleMint (10.18s)
--- PASS: TestMM_H03_ThrottlePerReplica (47.57s)
--- PASS: TestMM_H04_SpawnBudgetRace (7.48s)
--- PASS: TestMM_H06_KillPushAcrossReplicas (3.81s)
--- PASS: TestMM_H07_DeviceDeleteLostOnCrash (29.04s)
--- PASS: TestMM_H08_DeploymentStatusPerReplica (4.08s)
--- PASS: TestMM_H11_FileCustodyPerReplica (3.25s)
--- PASS: TestMM_H13_OBORootKeyDiverges (4.19s)
--- PASS: TestMM_H14_ConcurrentSameNameCreate (4.09s)
--- PASS: TestMM_H16_TenantQuotaRace (8.91s)
--- PASS: TestMM_H24_SecretWritesAcrossReplicas (8.81s)
--- PASS: TestMMI3Check (0.00s)
--- PASS: TestMM_S11_HostFailover (50.53s)
--- PASS: TestMM_S12_SmartPlacement (4.21s)
FAIL
FAIL	github.com/rosskukulinski/tailworks/e2e/multimgmt	1308.819s
```

S2's only error was `chaos_test.go:561: replica 1 already running`. Its
artifacts (`r1.log`) show the chaos goroutine's restart of replica 1 dying
at once on `dial tcp 127.0.0.1:…: connect: can't assign requested address`
(ephemeral-port exhaustion: this run overlapped `make test-pg`, the unit
tests and `make e2e-upgrade` on the same machine), after which the
quiescence loop could not restart a replica that had exited on its own
(`running()` says not running, `start()` says already running). Filed as
[#1065](https://github.com/rosskukulinski/tailworks/issues/1065)
(`agent-ready`, `flaky-test`). Rerun of S2 alone on a quiet machine: below.

### `make e2e-upgrade` (the migration is upgrade-relevant: AGENTS.md table)

Default (`scripts/upgrade-from.sh` could not reach GitHub, and this tree's
VERSION equals the newest release anyway, so "self"):

```
upgrade-from: no published release in rosskukulinski/tailworks (or GitHub unreachable): upgrading from this tree (self)
--- PASS: TestUpgradePreviousToCandidate (41.71s)
ok  	github.com/rosskukulinski/tailworks/e2e/upgrade	41.999s
```

Pinned to the newest published release, `TW_UPGRADE_FROM=v0.8.0` (a v0.8.0
tw-mgmt and tw-hostd serve a DO workload, then this tree takes over the
same store and applies the migration):

```
    upgrade_test.go:82: previous release: v0.8.0 (0.8.0)
    upgrade_test.go:240: previous release 0.8.0 serving: count 2 on h1-counter.ttest.ts.net
--- PASS: TestUpgradePreviousToCandidate (68.36s)
ok  	github.com/rosskukulinski/tailworks/e2e/upgrade	68.557s
```

That pinned run exercised the migration's first draft (`ingest TEXT`,
nullable); the committed migration is `TEXT NOT NULL DEFAULT ''` (house
style of every other `audit` column). Rerun with the committed one: below.

### `make e2e-multimgmt TW_MM_SEED=1 MM_RUN=TestMM_S2_RandomKills` (S2 alone, quiet machine: pass)

```
--- PASS: TestMM_S2_RandomKills (108.54s)
ok  	github.com/rosskukulinski/tailworks/e2e/multimgmt	108.833s
exit=0
```

Invariants I3, I5–I9 and I11 ok. With this, every scenario of the suite has
passed on this branch.

### `make e2e-upgrade TW_UPGRADE_FROM=v0.8.0` with the committed migration (pass)

```
    upgrade_test.go:82: previous release: v0.8.0 (0.8.0)
    upgrade_test.go:240: previous release 0.8.0 serving: count 2 on h1-counter.ttest.ts.net
--- PASS: TestUpgradePreviousToCandidate (41.50s)
ok  	github.com/rosskukulinski/tailworks/e2e/upgrade	41.792s
exit=0
```

### `TW_TEST_PG_NAME=tw-test-pg-879 make test-pg` (quiet machine: pass)

Both groups (store tests on SQLite and Postgres; the API tests on the
Postgres store). `TestAPIAuditIngestStaleServedBy` and
`TestAPIAuditIngestClampsTS` ran in both groups and passed on Postgres.

```
ok  	github.com/rosskukulinski/tailworks/mgmt	82.577s
ok  	github.com/rosskukulinski/tailworks/mgmt	90.008s
exit=0
```

A first run that overlapped the chaos suite, the unit tests and
`e2e-upgrade` had `TestStoreRetireRaisesMinBinary`,
`TestStoreRetireReplicaGroup` and `TestMigrateStoreCopy` fail to *connect*
(`dial tcp 127.0.0.1:…: connect: can't assign requested address`, the same
ephemeral-port exhaustion as S2); it was stopped and rerun alone.

### After merging `origin/master` (right before the PR)

`git merge origin/master`: clean (auto-merged `api/openapi.yaml`,
`docs/contracts/mgmt-api.md`, `mgmt/api/v1/api.gen.go`); `make api` on the
merged tree changed nothing; `make lint` exit 0 (`check-secrets: ok`);
`go test -count=1 ./mgmt/ ./cmd/tw/`:

```
ok  	github.com/rosskukulinski/tailworks/mgmt	22.047s
ok  	github.com/rosskukulinski/tailworks/cmd/tw	95.307s
```

The PRs that landed meanwhile (node cron, bundle gzip, sandbox donor, repo
settings, kv journal) touch none of the audit ingest code, so the long
suites above were not rerun after the merge.

## Known gaps / follow-ups

- The console shows the note as text after the description (`describe`);
  a filter for annotated records would need a store index on `ingest <> ''`.
- A metric for annotated records (`tw.platform.audit.annotated`, by reason)
  would let operators alert on a host writing stale records; not added here.
- Strict rejection (refuse instead of annotate) is for the retention design,
  as decided on #879.
- #1065: the chaos harness cannot restart a replica that exited on its own.
