# ADR-mgmt-replicas: mgmt replicas coordinate only through the shared store: its clock, conditional writes, intents in the change's transaction, and store leases for background work

**Date:** 2026-12-12
**Status:** Proposed (branch `adr-mgmt-replicas-897`, issue #897). Built:
every decision below is in master and was found and fixed by the
multi-replica chaos loop ([LEDGER](../../../e2e/multimgmt/LEDGER.md),
F1–F22); this ADR records it. The invariants run in `make e2e-multimgmt`,
`make test` and `make test-pg`.

## Context

[ADR-011](011-leases-conditional-writes-durable-store.md) chose stateless
`tw-mgmt` replicas over a durable store with no Raft, and
[ADR-028](028-database-lease-clock-hosts-fence-themselves.md) made the
database the lease clock (§1) and the hosts fence themselves (§3). Those two
records cover the namespace lease and the host side. They don't say how N
replicas that share one store stay correct for everything else they do:
minting, throttling, spawning, killing, auditing, refilling warm-key pools
and running upgrades.

The multi-replica chaos loop (`e2e/multimgmt`, [LOOP.md](../../../e2e/multimgmt/LOOP.md))
ran N = 3 real replicas on one Postgres under crashes, stalls, store
partitions, store restarts and clock skew. It tested hypotheses H01–H24
([LEDGER](../../../e2e/multimgmt/LEDGER.md)) and fixed the races it
confirmed (F1–F22). The fixes follow one model, but that model lives only in ledger
rows and code comments:

- replica registry: `mgmt/replicas.go` (`Replica`, `ReplicaLiveTTL`,
  `replicaConflictFor`; F6);
- the store clock: `mgmt/storeclock.go` (`dbClock`; F1) and skew
  reporting (F2);
- the audit outbox: `mgmt/auditoutbox.go`, `commitWithIntents` in
  `mgmt/sqlstore.go` (F22);
- durable device deletes (F10, F20, F21), the shared throttle (F7), host
  status in the store (F13), mint claims (F3), creates, budgets and quotas
  in the insert transaction (F12, F14, F17), one winner per kill (F15);
- one-replica leases: `warmpool/<tenant>/<pool>` (`mgmt/warmkeys.go`) and
  `upgrade/<run>` (`mgmt/upgrades.go`).

The December 2026 architecture audit (issue #897) asked for that model as
a design record, so a change to `mgmt` can be checked against it rather
than against 1,200 lines of ledger.

Not in scope: the namespace lease, host liveness and host fencing (ADR-028,
invariants I1 and I2 of LOOP.md), version skew between replicas
(ADR-041), and the platform stores' journals (ADR-044, ADR-060).

## Decision

1. **The store is the only coordination channel.** Replicas never talk to
   each other: no leader, no membership protocol, no replica-to-replica
   RPC. Every replica serves every API request and runs every background
   loop (reaper, mint workers, audit drain, device-delete sweep, warm-key
   pools, upgrade runs, DO failover). Anything a replica keeps in memory
   is a cache or a wake-up hint, never the authority: push targets are in
   the `hosts` row with the in-memory map as a cache (F8); host-reported
   deployment status is in the `deployments` row (F13); a credential
   long-poll wakes on a local notification but also re-reads the store
   every 250 ms, so it sees another replica's mint (F16); a throttle object
   holds no tokens of its own (F7).

2. **One clock: the store's.** Every decision about ownership or time is
   made with `Mgmt.now()`, the store clock: Postgres `clock_timestamp()`,
   sampled every 5 s and extrapolated with the local monotonic clock
   (`dbClock`), or the local clock for SQLite, which serves one replica.
   That covers what ADR-028 §1 lists (leases, host liveness, expiry and
   revocation windows, TTL reaping) and also the shared throttle's refills
   (F7), device-delete due times (F10), mint-claim staleness (F3), warm-key
   expiry and take margins, secret choices and the replica registry's
   `last_seen` (F6). A replica's wall clock is used only for timers, the
   policy cache's age and diagnostic timestamps.

3. **Races are decided by one conditional write.** Every contended
   transition is one conditional statement, or one transaction that
   re-checks its precondition under a row lock (`FOR UPDATE` on Postgres,
   the immediate transaction on SQLite). The loser sees a no-op and backs
   off; it never overwrites. As built:
   - mint: `pending → minting` claim with stale-claim takeover, and a
     custody name per key, so a loser deletes only its own entry (F3);
     a warm key is taken once (`TakeWarmKey`);
   - kill: the update refuses a row that is no longer live, so the first
     kill's tombstone and record stand (F15);
   - create: a UNIQUE conflict on the name means another replica created
     it, and the existing object is returned (F12a);
   - spawn budget and tenant quota: counted inside the insert transaction
     with the root row locked (F14, F17);
   - shared secrets (OBO root keys, the ID secret): `INSERT … ON CONFLICT
     DO NOTHING` into `secret_choice` names the winner; losers delete
     their candidate from custody and follow the row (F11, F12b);
   - host status: `UPDATE … WHERE` the value differs (F13);
   - read-modify-write of a custody entry (a workload's secrets) holds a
     Postgres advisory lock per workload (`LockName`, H24).

4. **A change and its follow-up intents commit together.** Work that must
   happen after a change, and must survive a crash between the two, is
   written as an intent in the change's own transaction, then done by any
   replica:
   - **audit:** the record is an intent row in `audit_outbox`, inserted
     before `Commit` (`commitWithIntents`). After commit it is appended to
     the hash chain and deleted from the outbox in one transaction,
     exactly once across replicas; every replica's reaper tick drains
     intents older than 3 s (F22);
   - **device deletes:** a kill, and a `ready` on a killed object, set
     `objects.device_delete_at` in the same write as the state change
     (F10, F21). A claim moves the due time forward (a lease, not a
     terminal mark); success is recorded explicitly; a claim whose holder
     died lapses and any replica's sweep retries (F20).

5. **Background work that must not run twice takes a store lease.** It
   uses the same lease table as namespaces, with the replica ID as holder
   and the store clock for expiry: `warmpool/<tenant>/<pool>` for refills,
   `upgrade/<run>` for each step of a fleet upgrade (ADR-041 §8). Mint
   claims and device-delete claims are leases on their own rows. Work that
   is safe to repeat because of (3) runs on every replica without a lease:
   the reaper (one winner per kill) and the audit drain (`DELETE …
   RETURNING`).

6. **Replicas register, and refuse a configuration that can't be
   shared.** Each replica has a stable ID in its state directory and a row
   in `replicas` (custody fingerprint, version, `last_seen` by the store
   clock), refreshed at start and every reaper tick; a row not seen for
   `ReplicaLiveTTL` is gone. A replica refuses to start next to a live
   replica if either uses file custody or their custody differs, and the
   reaper tick repeats the check and reports it in `/v1/status` (F6).
   Secrets every replica needs live in custody and are chosen through the
   store (4 and F11, F12b), never per state directory.

7. **A store outage fails static.** A store error, lock timeout or idle
   transaction timeout is `503 store_unavailable` with `Retry-After`,
   never a 404 or a hang (H18, H20); each replica's Postgres pool is
   bounded (F19). With `-tsnet-service`, a replica whose store stops
   answering withdraws from the Service (`ServiceGate`,
   [services.md](../../services.md)). Hosts ride out the outage as ADR-028
   §3 says.

### Invariants

These are the ADR's invariants. IDs are LOOP.md's, so the ledger, the
chaos oracle (`checkInvariants` in `e2e/multimgmt/chaos_test.go`) and this
record name them the same way. I1 and I2 (lease safety, fencing) belong to
ADR-028; I10 and I11 (cross-replica reads, Postgres health) are harness
checks that follow from (1) and (7).

| ID | Invariant | Decisions | Tests |
|---|---|---|---|
| I3 | At most one live auth key per object; every extra key is deleted; the custody value is the key the object uses | 3, 5 | `TestMM_H02_DoubleMint`, `TestStoreMintClaim`, `TestStoreWarmKeyTakeOnce`, oracle I3 |
| I4 | A tenant's registration rate holds across all replicas, and follows a changed limit | 1, 2 | `TestMM_H03_ThrottlePerReplica`, `TestStoreSharedThrottle`, `TestMM_H15_ThrottleFollowsTenantLimit`, `TestWarmKeyRefillRespectsThrottle` |
| I5 | Live descendants ≤ maxLive, depth ≤ maxDepth and objects ≤ the tenant quota, under concurrent creates on every replica | 3 | `TestMM_H04_SpawnBudgetRace`, `TestStoreCreateChildBudget`, `TestMM_H16_TenantQuotaRace`, `TestStoreTenantQuota`, `TestMM_S9_HotTenant`, oracle I5 |
| I6 | A killed object is terminal, killed once, pushed to its host by any replica, and its device is deleted even if the killing replica dies | 1, 3, 4 | `TestMM_H09_ConcurrentKillOnce`, `TestMM_H06_KillPushAcrossReplicas`, `TestMM_H07_DeviceDeleteLostOnCrash`, `TestStoreDeviceDelete`, `TestStoreDeviceDeleteClaimLapses`, `TestMM_F21_DeviceDeleteIntentIsAtomic`, `TestMM_S10_KillStorm`, oracle I6 |
| I7 | The audit chain verifies, with no forks, gaps or duplicates, and no state change commits without its record | 4 | `TestMM_H22_KillAndAuditCommitTogether`, `TestMM_H22_DeferredAppendIsNotLost`, `TestMM_H22_SkippedIntentNotRecorded`, oracle I7 and AuditComplete |
| I8 | With one replica dead, stalled or cut off from the store, ≥ 99 % of requests succeed within 5 s, and store errors are retryable 503s | 1, 7 | `TestMM_S1_RollingRestart` through `TestMM_S6_SlowPostgresOneReplica`, `TestMM_S7a_SimultaneousColdStart`, `TestStoreUnavailableMapping`, `TestTakeMaxConns`, oracle I8 |
| I9 | At quiescence nothing is stuck `pending` or `minting`, and nothing the reaper should kill is live | 2, 4, 5 | `TestMM_H05_CredentialWaitSeesOtherReplicasMint`, `TestMM_Soak`, oracle I9 in every scenario |

The registry (6) has `TestMM_H11_FileCustodyPerReplica`, and the store
clock (2) has `TestMM_H10_LeaseClockSkew`, `TestStoreClockPostgres`,
`TestDBClockExtrapolates` and `TestMM_S8_ClockSkew`. The timing constants
these decisions rely on (`ReplicaLiveTTL` against the reap interval,
`dbClockSyncEvery` against `MaxClockSyncAge`) are rows of ADR-028's timing
table, asserted by `TestTimingRelations`.

### Deliberately not provided

- **No leader.** No replica is special, so there is no election, no
  failover of a role and no window in which "the leader" is unknown.
- **No gossip or replica-to-replica invalidation.** A replica learns of
  another's write by reading the store, on the request path or by a short
  poll (F16). Cross-replica reads are consistent because every
  authoritative read goes to the store (I10), not because caches are
  kept coherent.
- **Clock skew is reported, not gated.** `/v1/status` shows each replica's
  offset from the store clock (`clock`, not ok above 2 s or when the
  sample is over 30 s old) and logs on each change, but a skewed replica
  keeps serving: after (2) its wall clock decides nothing (F2,
  `TestMM_F2_SkewGate`).
- **No replication of the store.** The store is one Postgres; its
  availability and backups are the operator's (`docs/postgres.md`).
  SQLite serves a single replica.

### Amendments to ADR-011 and ADR-028

When this ADR is numbered, ADR-011 and ADR-028 get dated amendment
paragraphs that point here, and their status becomes Amended:

- **ADR-011, "stateless controller replicas":** replicas hold no
  authoritative state outside the store and custody, but each has an
  identity (a stable replica ID and a `replicas` row) and may keep caches
  (decisions 1 and 6). Background work is coordinated by store leases
  (5). "Placement freezes when the store is unreachable" is, as built,
  `503 store_unavailable` and withdrawal from the Service (7).
- **ADR-028 §1:** the store clock also times the shared throttle, mint
  claims, device-delete claims, warm keys, secret choices and the replica
  registry (2).
- **ADR-028 §2:** of what it lists as left on the local clock, the
  throttle is now store-timed (F7) and the WIF issuer was removed by
  ADR-042. What remains is timers, the policy cache's age and diagnostic
  timestamps.

## Alternatives considered

**A leader replica.** Elect one replica (with a store lease) to run the
reaper, mints, refills and upgrades, and let the others only serve reads
and forward writes. Rejected: every leader handover is an outage of all
background work for at least a lease TTL; the leader's writes still have
to be fenced against a stalled former leader (S3 is exactly that case), so
the conditional writes of (3) are needed anyway; and request handling
would need forwarding. Per-job leases (5) give the same "one at a time"
only where it is needed, without a global role.

**Consensus among replicas (Raft).** Rejected by ADR-011 for its failure
mode (losing quorum takes out every tenant) and its operational cost; the
store already provides a single serialization point.

**Gossip or direct invalidation between replicas.** Would make in-memory
caches authoritative-ish and cut the 250 ms credential poll. Rejected:
it adds a membership protocol and a second channel that can disagree with
the store, for a latency gain the polls already make small.

**Partition tenants across replicas.** Give each tenant an owning replica
so its state can live in memory. Rejected: it needs membership,
rebalancing and handover, which is the leader problem per tenant.

**Refuse traffic on clock skew** (ADR-028 §2 as first written:
not-ready above 2 s). Rejected in F2: once (2) holds, skew affects no
ownership decision, so refusing costs availability and buys no
correctness.

**Audit in the change's transaction, appended to the chain there** (H22
option a), or an in-memory retry queue (option c). Option a would make
every audited change contend on the tenant's chain head and touch every
audited path; option c loses records on a crash. The outbox (option b,
chosen) keeps the change and its record atomic and the chain append
exactly once.

**Do nothing.** Keep the model in the ledger and in comments. Rejected by
issue #897: a reviewer of a new background loop or a new contended row
has no record to check it against, and the ledger is a run log, not a
design.

## Consequences and residual risks

- **Every new feature in `mgmt` has to fit the model.** A new background
  loop either is safe to run on every replica (by (3)) or takes a store
  lease (5); a new state change that needs a follow-up writes an intent
  in its transaction (4); a new time decision uses `m.now()` (2). The
  e2e-multimgmt suite catches a violation only if its workload exercises
  the new path; review against this ADR is the first check.
- **The store is a single point of failure and of contention.** All
  coordination is store load: hot rows (a tenant's throttle, a workload's
  lease row, a root object under a spawn storm) serialize every replica.
  S6 and S9 pass, but lock hold times grow with store latency (H17's
  effect was never isolated). A store outage stops every write and, after
  30 s, every stateful workload (ADR-028 §3).
- **Not every audited change is in its record's transaction yet.** Deny
  records and the tenant, host, undeploy, purge, OBO-root and volume-key
  records go through the outbox, but their admin state changes don't
  commit in the same transaction (LEDGER F22 note).
- **A stalled replica can't withdraw itself from the Service.** A
  SIGSTOPped replica keeps its Service advertisement, so callers need
  their own timeout and retry (LEDGER,
  "Still open" item 2).
- **Shared secrets and file custody.** A deployment that wants several
  replicas must use shared custody (setec); file custody is refused rather
  than silently diverging (6).
- **Polling costs.** Each credential long-poll re-reads the object every
  250 ms (F16). That is the price of (1) without invalidation.
- **The re-derivation cost ADR-011 names still applies** to every new
  state holder (locks, queues, cron, cluster mode); this ADR gives the
  pattern, not the proof.
- **Residual risks not yet tracked** (no issue yet): the admin records
  above, and the migration lock. `migrate` takes and releases its
  Postgres advisory lock through the connection pool (`mgmt/sqlstore.go`,
  `pg_advisory_lock` on `db.ExecContext`). That works only because
  migration runs on one goroutine, so the pool hands back the same
  connection; pinning a connection (`db.Conn`) removes the fragility
  (LEDGER, H01 note). Not a bug today.

*Lesson:* every fix in F1–F22 turned an assumption that one process
decides into a conditional write or an intent in the store. A design
review of a new `mgmt` path should ask the same two questions first:
which clock, and what decides a race.
