# ADR-mgmt-replicas: tw-mgmt replicas coordinate only through the shared store: its clock, conditional writes, intents in the change's transaction, and store leases for one-replica work; no leader

**Date:** 2026-12-12
**Status:** Accepted (2026-12-12), recording what is built on master: the
multi-replica fixes F1–F22 of the mm loop (`e2e/multimgmt/LEDGER.md`,
2026-11-11 to 2026-11-13) and what later PRs added on the same model
(warm-key pools, upgrade runs, DO failover, `mgmt:TestTimingRelations`).
Results: `make e2e-multimgmt` (nightly), the `TestMM_*` tests in `mgmt/`
and `hostd/`, [postgres.md](../../postgres.md#several-mgmt-replicas-ha),
[services.md](../../services.md#mgmt-replicas-svctw-mgmt). Amends
[ADR-011](011-leases-conditional-writes-durable-store.md) and
[ADR-028](028-database-lease-clock-hosts-fence-themselves.md) (dated
notes there). Issue [#897](https://github.com/rosskukulinski/tailworks/issues/897).

## Context

- ADR-011 decided "leases as conditional writes on a durable store;
  stateless controller replicas; no Raft", and ADR-028 decided that the
  database is the lease clock and that hosts fence themselves. Neither
  says what makes several replicas on one store safe beyond the lease.
- The mm loop (`e2e/multimgmt/LOOP.md`) ran N = 3 real `tw-mgmt`
  processes on one Postgres under crashes, stalls, store partitions,
  store restarts, slow queries and clock skew, against invariants I1–I11.
  It confirmed and fixed most of its 24 hypotheses (H01–H24). Every fix
  (F1–F22) moved some piece of state or some decision out of a
  replica's memory or clock and into the store. Those mechanisms are
  recorded only as F-rows in the ledger and in code comments (audit
  finding architecture-02, `security/audit-2026-12/architecture.md` §4.2).
- This ADR writes them down as one design. It re-decides nothing: where a
  question is open it names the issue.
- **Not in scope:** the host's fence and the timing table (ADR-028); DO
  storage replication and its bucket epoch (ADR-056); platform-store
  journals (ADR-044, ADR-060); version skew and upgrade runs (ADR-041
  §7–8); locks for tenant code (ADR-065); the `svc:tw-mgmt` Service
  itself ([services.md](../../services.md#mgmt-replicas-svctw-mgmt)).

## Decision

1. **The store is the only coordination channel.** Replicas share one
   Postgres store (`docs/postgres.md`); SQLite is the one-replica store
   (`tw up`). There is no leader, no election, no gossip and no traffic
   between replicas. Every replica serves the whole API and runs the same
   background loops (decision 7). What a replica keeps in memory is a
   cache that the store can overrule: the throttle objects (state in the
   store, F7), push targets (persisted in the `hosts` row, F8), the
   per-replica change notification behind credential long-polls (which
   also re-reads the store every 250 ms, F16), deployment status (written
   to the store, never cached, F13).

2. **One clock: the store's** (F1, ADR-028 §1). `Mgmt.now()`
   (`mgmt/service.go`) is the store clock whenever the store has one.
   On Postgres `dbClock` (`mgmt/storeclock.go`) samples `clock_timestamp()`
   at open and every 5 s (`dbClockSyncEvery`) and extrapolates between
   samples on the local monotonic clock, so a wall-clock step on a replica
   never reaches a decision and `now()` costs no round trip. The value is
   passed into the conditional write that acquires, renews, claims or
   expires. Every lease, liveness, claim, release-window, revocation and
   TTL decision goes through it. On SQLite the store clock is the machine's
   clock. Still on the local clock, because they decide no ownership: the
   WIF issuer's JWT `iat`/`exp`, the policy cache's age and local timers.
   Tests: `TestMM_H10_LeaseClockSkew` (0–20 s skew both ways),
   `TestDBClockExtrapolates`, `TestStoreClockPostgres`,
   `TestStoreClockSQLite`, `TestMM_S8_ClockSkew`.

3. **Skew is reported, not gated** (F2, a deliberate change from ADR-028
   §2's "not-ready"). `GET /v1/status` has `clock {source, ok, offsetMs,
   syncAgeMs, message}`; `ok` is false beyond `MaxClockOffset` (2 s) or
   when the last sample is older than `MaxClockSyncAge` (30 s), and the
   change is logged once. A skewed replica keeps serving, since after
   decision 2 skew changes no ownership. Test: `TestMM_F2_SkewGate`.

4. **Ownership is a lease with an epoch, taken by one conditional write.**
   `AcquireLease`, `RenewLease`, `MoveLease` and `ReleaseLease`
   (`mgmt/sqlstore.go`, "leases") each are one statement: acquire inserts
   epoch 1 or takes an expired, released or own lease at epoch + 1; renew
   succeeds only for the same (holder, epoch); move hands it over at
   epoch + 1 only while the old holder still holds it; release keeps the
   row so epochs never go back. The epoch is the fencing token: a commit
   conditional on a lease (`Fence`, `mgmt/store.go`) re-reads the lease
   row `FOR SHARE` in its transaction (H17), and credentials and worker
   secrets are released only to the holder at the current, unexpired epoch
   (`mgmt/secrets.go` `ReleaseSecrets`, `lease_lost`). A move off a silent
   host is guarded (F4, ADR-028 §3); a still-valid lease on a host
   placement thinks dead is explained as `lease_held` with Retry-After,
   never handed out (F5). Tests: `TestMM_F4_GuardedTakeover`,
   `TestMM_F5_LeaseHeldExplains`, `TestMM_S3_StallLongerThanLease`,
   `TestMM_S11_HostFailover`, `TestMM_H24_SecretWritesAcrossReplicas`.

5. **Every contended action has one winner, decided in the store.** Each
   is a single conditional write or one transaction holding a row lock;
   the loser skips silently or returns the winner's result.
   - **Mint** (F3, F18): `ClaimMint` moves an object `pending → minting`
     under the replica's stable ID, with takeover of a claim older than
     `MintClaimTTL` (60 s); custody names are per key, so a loser deletes
     only its own entry. The worker claims first, then spends a throttle
     token. Warm keys are taken once by `TakeWarmKey`
     (`mgmt/warmstore.go`). Tests: `TestMM_H02_DoubleMint`,
     `TestStoreMintClaim`, `TestStoreWarmKeyTakeOnce`, `TestMMI3Check`.
   - **Registration throttle** (F7, F15, F18): one `tenant_throttle` row per
     tenant, read and written in one transaction (`UpdateThrottle`), timed
     by the store clock, following the tenant's current limit. Tests:
     `TestMM_H03_ThrottlePerReplica`, `TestStoreSharedThrottle`,
     `TestMM_H15_ThrottleFollowsTenantLimit`.
   - **Quota and spawn budget** (F14, F17): `CreateObjectChecked` locks the
     tenant row, then the root row, counts, and inserts or refuses
     (`object_quota_exceeded`, `spawn_budget_exceeded`). Creates in one
     tenant are serialised across replicas. Tests:
     `TestMM_H04_SpawnBudgetRace`, `TestMM_H16_TenantQuotaRace`,
     `TestStoreCreateChildBudget`, `TestStoreTenantQuota`.
   - **Create by name** (F12): a UNIQUE violation means another replica
     created it; the existing object is returned as on the idempotent
     path. Test: `TestMM_H14_ConcurrentSameNameCreate`.
   - **Kill** (F15): the update returns `errAlreadyDead` when the row is no
     longer live, so the first kill's tombstone and audit record stand.
     Test: `TestMM_H09_ConcurrentKillOnce`.
   - **Device delete** (F10, F20): `objects.device_delete_at` is a due
     time; `ClaimDeviceDelete` takes it as a 2-minute lease, success is
     recorded explicitly, and any replica's sweep retries a lapsed claim.
     Tests: `TestMM_H07_DeviceDeleteLostOnCrash`, `TestStoreDeviceDelete`,
     `TestStoreDeviceDeleteClaimLapses`.
   - **Secrets every replica must agree on** (F11, F11b, F12): the OBO
     root key per tenant, the WIF issuer signing key and the ID secret are
     chosen once through a `secret_choice` row (`ChooseSecret`, insert or
     keep the existing choice); candidates live in custody under per-key
     names and losers delete theirs (`mgmt/sharedsecret.go`,
     `mgmt/obo.go`). Tests: `TestMM_H13_OBORootKeyDiverges`,
     `TestMM_F11_OBORootChosenOnce`, `TestMM_F12_IdentityConflictStillRefused`.
   - **A workload's secrets** (H24, #578): one custody entry changed by
     read-modify-write under a Postgres advisory lock per workload
     (`LockName`, `mgmt/sqlstore_namelock.go`). Tests:
     `TestMM_H24_SecretWritesAcrossReplicas`, `TestStoreLockName`.

6. **Side effects commit with the change as intents** (F21, F22). An
   audit record that describes a state change is an intent carried in the
   request context to the one store call that makes the change; that call
   inserts it into `audit_outbox` before `Commit` (`mgmt/auditoutbox.go`),
   so the change and its record commit together or not at all. After
   commit, `DrainAuditIntent` deletes the intent and appends it to the hash
   chain in one transaction, exactly once across replicas; every
   replica's reaper tick drains intents older than 3 s. A no-op update
   withdraws its intent. Bound to the change today: create, spawn, mint,
   credential release, ready, remint, kill, device delete, deploy. A
   kill's device-delete intent is written in the same update as
   `status=killed`, and `Ready` on a killed object uses the same durable
   path. Tests: `TestMM_H22_KillAndAuditCommitTogether`,
   `TestMM_H22_DeferredAppendIsNotLost`,
   `TestMM_F21_DeviceDeleteIntentIsAtomic`, the soak's AuditComplete check.

7. **Every replica runs the background work; one-replica work takes a
   store lease.** Each replica's reaper tick (`DefaultReapInterval`, 10 s;
   `Mgmt.Start`, `mgmt/service.go`) refreshes its registry row, checks the
   clock, sweeps device deletes, drains the audit outbox, re-queues pending
   mints, purges retired journals and runs `Reap` (TTL, dead parent, pool
   orphans). Each replica also runs per-tenant mint workers, the retention
   pruner, the DO failover pass (ADR-056) and the warm-pool and upgrade
   loops. That is safe because every action inside them is one of the
   decision-5 writes: two replicas reaping the same object produce one
   kill. Work that must not run twice at once takes a named store lease
   held by the replica ID: `warmpool/<tenant>/<pool>` for refills
   (`mgmt/warmkeys.go`) and `upgrade/<run>` for each step of a fleet
   upgrade (`mgmt/upgrades.go`, ADR-041 §8), so a run survives the CLI and
   the replica that started it.

8. **Replicas register themselves and refuse a configuration they can't
   share** (F6). The `replicas` table holds each replica's stable ID
   (`<state-dir>/replica.id`, also the mint-claim owner, so a restarted
   replica reclaims its own claims), custody fingerprint, version and
   `last_seen` by the store clock; a replica is live for `ReplicaLiveTTL`
   (30 s), refreshed at start and on every reaper tick
   (`TestTimingRelations` keeps two ticks inside it). `Start` and
   `PreflightReplica` (`mgmt/replicas.go`) refuse a second live replica
   when either uses file custody or their custody differs, so replicas
   share setec; a conflict that appears later is logged and makes
   `/v1/status` `replicas.ok` false. Version skew between replicas is
   ADR-041's: N and N−1 may run together, contract migrations wait while an
   older replica is live (`TestContractMigrationsWaitForOlderReplicas`),
   and concurrent migrations are serialised by an advisory lock. Tests:
   `TestMM_F6_ReplicaRegistry`, `TestMM_H11_FileCustodyPerReplica`,
   `TestMM_H01_StartupAdvisoryLock`, `TestMM_S7a_SimultaneousColdStart`,
   `TestStoreConcurrentLegacyMigration`.

9. **A replica that loses the store says so and steps aside.** Store
   unavailable, lock timeout or idle-transaction timeout map to
   `503 store_unavailable` with Retry-After, never to a 404 (H18, H20;
   `TestStoreUnavailableMapping`). Each replica's Postgres pool is bounded
   (default 16, `?tw_max_conns=`; F19, `TestTakeMaxConns`). With
   `-tsnet-service svc:tw-mgmt` each replica advertises the Service only
   while its store answers (`mgmt/svcgate.go`: 3 failed checks withdraw it,
   1 success restores it, SIGTERM withdraws first), and a withdraw drops
   keep-alives so hosts' pooled connections move (H12).

**Invariants.** The design holds these, checked by the `e2e/multimgmt`
oracle on every scenario and soak (LOOP.md has the full wording, and I1,
I2, I10, I11 as well):

| ID | Invariant | Mechanism | Tests besides the scenarios |
|---|---|---|---|
| I3 | at most one live auth key per object; custody matches the key used | decision 5, mint | `TestMM_H02_DoubleMint`, `TestMMI3Check` |
| I4 | a tenant's key creation rate across replicas stays within its limit | decision 5, throttle | `TestMM_H03_ThrottlePerReplica` |
| I5 | live descendants and depth within budget; quota held | decision 5, quota | `TestMM_H04_SpawnBudgetRace`, `TestMM_H16_TenantQuotaRace` |
| I6 | killed objects are terminal, the host learns, no device is left | decisions 5 and 6 | `TestMM_H06_KillPushAcrossReplicas`, `TestMM_H07_DeviceDeleteLostOnCrash`, `TestMM_S10_KillStorm` |
| I7 | the audit chain verifies with no gap, fork or duplicate; every kill and create has its record | decision 6 | `TestMM_H22_*`, `TestMM_S5_PostgresRestart` (AuditComplete) |
| I8 | with one replica dead, stalled or cut off, ≥ 99 % of requests succeed within 5 s | decisions 1 and 9 | `TestMM_S1`–`S6` |
| I9 | at quiescence nothing is stuck pending and nothing reapable is live | decisions 5 and 7 | `TestMM_S2_RandomKills`, `TestMM_H05_CredentialWaitSeesOtherReplicasMint` |

**What happens when something fails** (the scenarios that show it are in
LEDGER.md; the host side is ADR-028):

- *A replica crashes or restarts* (S1, S2, S7): the others keep serving;
  its mint claims go stale after 60 s or are reclaimed when it restarts
  with the same ID; its device-delete claims lapse after 2 min; its
  outbox intents are drained by any replica.
- *A replica stalls* (S3, SIGSTOP past the 45 s lease): it can't withdraw
  from `svc:tw-mgmt`, so callers time out and retry; when it resumes, its
  writes are refused by the epoch and the claims it held were taken over.
- *One replica loses the database* (S4, S6): it answers 503 and withdraws;
  the others carry the load.
- *The database fails over or restarts* (S5): every write fails with 503
  meanwhile; past 30 s hosts fence their stateful workloads (ADR-028 §3,
  [postgres.md](../../postgres.md#what-the-fence-assumes-of-the-database)).
  The store clock keeps extrapolating and `clock.ok` turns false after
  30 s.
- *Clock skew* (S8): reported, no effect on ownership.

## Alternatives considered

- **A single leader elected through the store**, the others standing by
  or proxying. It would make background work run once by construction
  and remove the per-replica scans. It adds a failover gap on every
  leader loss, a second liveness mechanism to get right, and a split
  between "leader-only" and "any replica" code paths that every new
  feature has to place. The mm loop showed that most races were in the
  API paths, which every replica would still serve, so a leader would not
  have removed the need for decision 5. Kept instead as a per-task
  option: work that must run once takes a store lease (decision 7), which
  is where #899 proposes to move the reaper.
- **A store per replica**, replicated between them. Every invariant above
  would need a replication protocol and a conflict rule, and the shared
  store is already the system of record for platform stores (ADR-044).
  Rejected.
- **A consensus layer** (Raft, or an external coordination service).
  ADR-011 rejected it: losing quorum takes out every tenant, and it is
  one more stateful system for a self-hosted operator to run and back up.
  Postgres with conditional writes and a managed failover gives the lease
  decisions one linearizable home in a dependency the operator already
  runs and backs up.
- **Leases on S3 conditional writes** (ADR-011's first form). Not built:
  ADR-028 made the database the clock, and the leases live next to the
  rows they fence.
- **Refusing traffic on clock skew** (ADR-028 §2 as first written).
  Changed by F2: after decision 2, refusing would cost availability and
  buy no correctness.
- **Audit in the change's own transaction** (H22 option a) or **an
  in-memory retry queue** (option c). (a) touches every audited path; (c)
  loses records on a crash. The outbox (option b) was chosen.
- **Doing nothing: in-memory state per replica**, as before the loop.
  H02, H03, H04, H06, H07, H08, H09, H11, H13, H14, H16, H22 and H24 are
  what that cost: lost credentials, a throttle three times its limit,
  budgets exceeded by one, a lost device delete, diverging secrets and
  dropped audit records.

## Consequences and residual risks

- **Correctness does not depend on replica clocks or on which replica a
  request reaches.** It depends on the database: its clock, its
  isolation, and its availability. The design assumes a database failover
  under 30 s; longer, and every stateful workload on every host stops
  until it is back. The RTO is documented in postgres.md; the slow-upgrade
  case is [#909](https://github.com/rosskukulinski/tailworks/issues/909).
- **Background work scales with replicas × objects.** Every replica's
  `Reap` lists every live object of every tenant every 10 s, with no
  status index; the conditional kill keeps it correct, not cheap. Leasing
  it to one replica is [#899](https://github.com/rosskukulinski/tailworks/issues/899);
  the reaper has no blast-radius guard against a wrong reap reason,
  [#902](https://github.com/rosskukulinski/tailworks/issues/902).
  Heartbeat fan-in (lease lookups per host per second) is
  [#898](https://github.com/rosskukulinski/tailworks/issues/898).
- **The store clock is approximate.** Between samples a decision's error
  is the sampling round trip plus the local oscillator's rate drift since
  the last sample, which ADR-028 §4's margin covers. If the store doesn't
  answer at open, `dbClock` falls back to the local clock until the first
  sample, and during a long outage it extrapolates from the last one;
  `clock.ok` reports both. No issue tracks a refusal to decide before the
  first sample.
- **Admin records are not yet atomic with their change.** Refusals and the
  tenant, host, undeploy, purge, OBO-root and volume-key records go
  through the outbox (`Mgmt.audit`), so a failed chain append is retried,
  but the admin change and its record are separate writes. Recorded as a
  follow-up under F22; no issue tracks it yet.
- **A stalled replica keeps its place behind `svc:tw-mgmt`** until it
  resumes; callers must keep a timeout and retry (`mgmt/svcgate.go`).
- **The migration lock is taken through the connection pool**
  (`pg_advisory_lock` on `db.ExecContext`, `mgmt/sqlstore.go` `migrate`).
  It works because migration runs on one goroutine; H01 records the latent
  fragility (pin a connection). Not a bug today.
- **Platform events** (clock skew, replica conflict, version skew) appear
  in `/v1/status` and logs only; a push path is
  [#903](https://github.com/rosskukulinski/tailworks/issues/903). The
  FMEA's control-plane blackhole has no fault injection yet,
  [#904](https://github.com/rosskukulinski/tailworks/issues/904).
- **Every new piece of shared state has to be placed in decision 5 or 6.**
  A per-process mutex is not a lock across replicas (H24 was that bug,
  found after the loop). The check is `make e2e-multimgmt` (AGENTS.md:
  anything in mgmt every replica runs), nightly.
- **Lesson:** "stateless replicas" was true of the code's intent and false
  of its memory. Every bug the loop found was a cache, a clock or a
  mutex that one replica treated as the truth.
