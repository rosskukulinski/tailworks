Last update: 2026-12-12 23:05 PT. Issue #1053 fixed: the mint commit's landed check is three-valued (landed / not landed / unknown); an unknown outcome is reconciled later instead of undone. All gates green; e2e-multimgmt S10 I3 clean (two unrelated port-exhaustion failures in the full run pass alone). Gates below.

## What

`make e2e-multimgmt` `TestMM_S10_KillStorm` under load (two suites on one
machine) failed I3 once with a `minted` object whose credential release
answered `custody: not found`. The mint commit path writes custody, then
commits the object as minted. When the commit returns an error,
`mintLanded` re-reads the object to tell "landed, acknowledgement lost"
from "did not land". It returned `false` when that read itself failed, so
under a store slow enough to fail the commit, the read on its
`mintFinishTimeout` budget failed too, "unknown" became "did not land",
and `undo()` deleted the key at the API and the custody entry of an
object whose commit had landed: `minted`, `key_id` set, custody gone,
never ready. The pooled-key adopt path (`adoptWarmKey`) had no landed
check at all: any commit error discarded the key and the object's entry.

## Change

- `mgmt/mintundo.go` (rewritten): `mintLanded` returns `(landed, known
  bool)`. `readMintOutcome` reads the object until its context runs out,
  pausing `mintReadBackoff` (250 ms, doubling) between reads that fail
  fast; `ErrNotFound` is known (the object holds no key). `known == false`
  means no read answered within `mintFinishTimeout`.
- Unknown outcome: `reconcileMint` logs `mint outcome unknown;
  reconciling` (warn, object/tenant/key IDs, the commit's error) and
  starts a goroutine on `m.wg` (Close waits for it). `settleMint` reads
  the object again after `mintReconcileBackoff` (1 s, doubling to
  `mintReconcileMaxBackoff` 8 s), at most `mintReconcileAttempts` (10)
  times, each read on a fresh `mintFinishTimeout` context. Known: keep
  when `object.KeyID == attempt's key` (run the attempt's `kept` hook,
  notify credential waiters) else `undo()` (the attempt's key and its
  own custody entry). On `m.ctx` done it reads once more and stops. After
  the last attempt it logs at error with object, tenant, key and custody
  IDs (`mint outcome unresolved`; the key expires at the API within
  `KeyExpiry`). Worst case ≈ 113 s; `TestTimingRelations` keeps it under
  `KeyExpiry` and `mintReadBackoff < mintFinishTimeout`.
- Metric: `tw.platform.mint.unknown{tw.mint.resolution=kept|undone|unresolved}`
  (`metrics_sli.go`, counted when the reconcile settles), documented in
  `docs/observability.md`, pinned in `TestPlatformMetrics`.
- `mgmt/service.go` `mintOne`: the commit-error block is now a switch on
  `(landed, known)`; the unknown case hands `undo` to `reconcileMint` and
  returns the error (the worker retries; a retry sees the object minted,
  or mints again while the reconcile settles the first key).
- `mgmt/warmkeys.go` `adoptWarmKey`: same switch; `adoptAttempt`
  (mintundo.go) builds the attempt: undone, the object's entry goes and
  the pool key is revoked with its row (`revokeWarm`); kept, the pool's
  custody copy and warm row go, as on the success path.
- `e2e/multimgmt/LEDGER.md`: row F23 in the fix table.
  `e2e/multimgmt/i3oracle_test.go`: the tolerance text names the
  reconcile window (not tolerated: a second live key during it is a
  reconcile still running, visible in the replica log).
- `changes/fix-mint-landed-1053.md` (fix, `upgrade: []`).

Design choice: a per-attempt goroutine with backoff rather than a hook in
`sweepPending`. The sweep lists pending objects on the reaper tick (10 s;
an hour in tests), knows nothing of keys, and the attempt's undo needs the
tenant's API client and the custody name; the goroutine holds them in a
closure, is bounded, is waited for by Close, and is testable without the
reaper. State is not persisted: a replica SIGKILLed mid-reconcile leaves
its key to expire at the API, as the SIGKILL window I3 already tolerates.

## Tests

`mgmt/mintunknown_test.go` (new). `unknownStore` embeds `*SQLStore`
(keeps every optional capability), fails the first unfenced
pending → minted commit of the test's namespace after letting it land or
not, then fails the object's reads once or until `recover()`.

- `TestMintLandedReadRetried`: landed, one failed read → the retry sees
  it; no undo, no reconcile; credential released (the issue's first
  "done when").
- `TestMintUnknownOutcomeKept`: landed, every read fails for the mint's
  budget → `mint outcome unknown; reconciling`; key and custody entry
  still there; after `recover()` → `outcome=kept`; credential released.
- `TestMintUnknownOutcomeUndone`: not landed, reads fail → unknown, key
  live meanwhile; after `recover()` → `outcome=undone`: key deleted at
  the fake API, custody entry `ErrNotFound`; the object is minted with
  another key and that credential is released (the issue's second "done
  when").
- `TestWarmAdoptUnknownOutcomeKept` / `…Undone`: the same two outcomes on
  the pooled-key adopt path (pool custody copy and warm row gone in both).

**Before the fix** (readMintOutcome returning `known` on a failed read,
the old behaviour), all five fail; the first with the production symptom:

```
    mintunknown_test.go:190: custody entry tw/tn_059485b7/a-voolxn45lj/authkey/k1: not found
--- FAIL: TestMintLandedReadRetried (2.96s)
--- FAIL: TestMintUnknownOutcomeUndone (37.91s)
--- FAIL: TestMintUnknownOutcomeKept (37.96s)
--- FAIL: TestWarmAdoptUnknownOutcomeUndone (37.98s)
--- FAIL: TestWarmAdoptUnknownOutcomeKept (38.01s)
FAIL	github.com/rosskukulinski/tailworks/mgmt	38.579s
```

**With the fix** (`go test -race -count=1 -v -run 'TestMintLandedReadRetried|TestMintUnknownOutcome|TestWarmAdoptUnknownOutcome|TestMintUndoAfterStall|TestMintFinishesAcrossShutdown|TestTimingRelations|TestStoreImplementsAll|TestStoreCapabilitiesListed|SLI|Metrics' ./mgmt/`):

```
--- PASS: TestTimingRelations (0.00s)
--- PASS: TestStoreCapabilitiesListed (0.22s)
--- PASS: TestStoreImplementsAll (2.50s)
--- PASS: TestPlatformMetrics (3.05s)
--- PASS: TestMintFinishesAcrossShutdown (3.11s)
--- PASS: TestMintLandedReadRetried (3.35s)
--- PASS: TestMintUndoAfterStall (9.10s)
    mintunknown_test.go:223: 5 reads of a-hemiwr3dgc failed before the store answered; key k1 kept
--- PASS: TestMintUnknownOutcomeKept (9.12s)
    mintunknown_test.go:258: key k1 undone; object minted with k2
--- PASS: TestMintUnknownOutcomeUndone (9.14s)
--- PASS: TestWarmAdoptUnknownOutcomeKept (9.14s)
    mintunknown_test.go:336: pooled key k3 undone; object minted with k4
--- PASS: TestWarmAdoptUnknownOutcomeUndone (9.15s)
ok  	github.com/rosskukulinski/tailworks/mgmt	10.670s
```

The tests poll real sockets (httptest fake API, the unix-socket API), so
they wait on conditions with deadlines, not synctest; the only real time
spent is the mint's own `mintFinishTimeout` budget (5 s) and the
reconcile's first 1 s backoff.

## Gates

`go test -count=1 ./mgmt/`:

```
ok  	github.com/rosskukulinski/tailworks/mgmt	23.429s
```

`make lint` (exit 0):

```
go vet -tags e2eobs ./e2e/observability/...
go vet -tags e2emultimgmt ./e2e/multimgmt/...
check-secrets-test: ok (11 fixtures)
check-secrets: ok
```

`TW_TEST_PG_NAME=tw-test-pg-1053 make test-pg` (exit 0; store tests on SQLite + Postgres 17, then the API tests on Postgres; 122 top-level tests):

```
ok  	github.com/rosskukulinski/tailworks/mgmt	98.738s
ok  	github.com/rosskukulinski/tailworks/mgmt	77.218s
full log: /tmp/tw-test-pg-1053.log
exit=0
```

`TW_MM_PG_NAME=tw-mm-pg-1053 TW_MM_PG_PORT=55455 make e2e-multimgmt` (seed 1;
1525 s; exit 2: two failures, both environmental, see below). Result lines:

```
--- PASS: TestMM_S2_RandomKills (109.24s)
--- PASS: TestMM_S3_StallLongerThanLease (96.59s)
--- PASS: TestMM_S4_PostgresPartitionOneReplica (99.49s)
--- PASS: TestMM_S5_PostgresRestart (132.18s)
--- PASS: TestMM_S6_SlowPostgresOneReplica (87.65s)
--- PASS: TestMM_S1_RollingRestart (91.31s)
--- PASS: TestMM_S7a_SimultaneousColdStart (101.98s)
--- PASS: TestMM_S8_ClockSkew (89.69s)
--- PASS: TestMM_S9_HotTenant (148.74s)
--- PASS: TestMM_S10_KillStorm (121.44s)
--- FAIL: TestMM_Soak (92.85s)
--- PASS: TestMM_H01_StartupAdvisoryLock (3.86s)
--- PASS: TestMM_H02_DoubleMint (27.28s)
--- PASS: TestMM_H03_ThrottlePerReplica (51.82s)
--- PASS: TestMM_H04_SpawnBudgetRace (20.38s)
--- PASS: TestMM_H06_KillPushAcrossReplicas (18.35s)
--- PASS: TestMM_H07_DeviceDeleteLostOnCrash (54.14s)
--- PASS: TestMM_H08_DeploymentStatusPerReplica (18.34s)
--- FAIL: TestMM_H11_FileCustodyPerReplica (20.90s)
--- PASS: TestMM_H13_OBORootKeyDiverges (28.19s)
--- PASS: TestMM_H14_ConcurrentSameNameCreate (6.54s)
--- PASS: TestMM_H16_TenantQuotaRace (13.76s)
--- PASS: TestMM_H24_SecretWritesAcrossReplicas (17.09s)
--- PASS: TestMMI3Check (0.00s)
--- PASS: TestMM_S11_HostFailover (58.99s)
--- PASS: TestMM_S12_SmartPlacement (13.92s)
FAIL
FAIL	github.com/rosskukulinski/tailworks/e2e/multimgmt	1525.025s
FAIL
exit=2
```

S10, the scenario of #1053, passes with I3 clean:

```
chaos_test.go:570: I3 ok: objects with >1 undeleted key: 0 []; minted objects whose credential can't be released: 0/395 []; SIGKILL orphans tolerated: 0 []
```

Every scenario that checks I3 reports `objects with >1 undeleted key: 0` and
`minted objects whose credential can't be released: 0/N` (N = 669, 543, 574,
703, 574, 820, 395, 418). No replica logged `mint outcome unknown` in this
run (grep over `e2e/multimgmt/results/*/r*.log`): the store never got slow
enough for the reconcile to run, so the e2e result shows the fix regressed
nothing rather than exercising it; the unit tests exercise it.

**The two failures are ephemeral-port exhaustion on this Mac**, not mint
logic: every replica of both tests logged `dial tcp 127.0.0.1:<port>:
connect: can't assign requested address` (EADDRNOTAVAIL) against Postgres.
The Soak's r0/r1/r2 logged it 58, 47 and 63 times from 22:28:02 on
(`results/20261213T062716Z-SOAK-seed1/r*.log`), which is what its
`I8 VIOLATED: 1008/18838 ops failed with a transport error or 5xx outside
declared outages (5.35%); identity_pending (retryable) 46; failures inside
outages 16357` counts. H11's two replicas could not open a single store
connection (`tw-mgmt: store: failed to connect … can't assign requested
address`), so the test saw no "refusing to start" line. Both ran about 20
min into the suite, after the preceding scenarios' connection churn. Rerun
alone below.

Rerun of the two alone (`TW_MM_PG_NAME=tw-mm-pg-1053 TW_MM_PG_PORT=55455
make e2e-multimgmt MM_RUN='TestMM_Soak|TestMM_H11_FileCustodyPerReplica'`,
exit 0):

```
chaos_test.go:570: I3 ok: objects with >1 undeleted key: 0 []; minted objects whose credential can't be released: 0/313 []; SIGKILL orphans tolerated: 0 []
chaos_test.go:570: I6 ok: devices of killed objects never deleted: 0 []
chaos_test.go:570: I8 ok: 0/1222 ops failed with a transport error or 5xx outside declared outages (0.00%); identity_pending (retryable) 11; failures inside outages 0
chaos_test.go:570: AuditComplete ok: killed objects without a kill record: 0; objects without a create/spawn record: 0; outbox left: 0
--- PASS: TestMM_Soak (153.17s)
--- PASS: TestMM_H11_FileCustodyPerReplica (20.88s)
ok  	github.com/rosskukulinski/tailworks/e2e/multimgmt	174.443s
```

## Not run

- Full `make test`: CI's job.
- The issue's load reproduction (a second `make e2e-multimgmt` running at
  the same time): not attempted on this machine, which already exhausted
  its ephemeral ports under one suite. The unit tests reproduce the
  failure deterministically instead (an `unknownStore` whose reads fail
  for the mint's whole budget).
- Suites needing credentials, a real tailnet or KVM: not touched by this
  change.

## Known gaps

- Reconcile state lives in the replica's memory. A replica SIGKILLed
  during the (at most ~2 min) window leaves the attempt's key to expire
  at the API, as the SIGKILL window I3 already tolerates, plus possibly
  one unreferenced custody entry. Persisting attempts in the store would
  let any replica finish them; not done here (the window is bounded and
  logged).
- The `tw.mint.duration` histogram does not count a mint settled by the
  reconcile (`sp.observe` runs only on the synchronous success path).
