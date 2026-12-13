# Architecture audit (ws-architecture), 2026-12-12

Master `ae6ab507` (release line 0.7.0). Read-only review of the design docs
(RFC, ADR-001…060, docs/*.md) against the code, with `go list` for the
import graph and `gh` for issue history. Nothing was run beyond `go list`.
Security findings belong to the sibling workstreams (security-mgmt,
security-dataplane, processes); this report covers structure, invariants,
failure modes, drift, complexity, data, scale and operability.

Every code claim carries a `file:line` at master `ae6ab507`; every design
claim cites an RFC section or ADR. "mm LEDGER" is `e2e/multimgmt/LEDGER.md`,
the multi-replica chaos loop's ledger; "As built" is the table at the top of
`docs/design/RFC.md`.

## 0. Summary

tailworks is a control plane (tw-mgmt: tenants, deployments, leases,
mints, audit, platform-store journals) plus a host agent (tw-hostd, which
links netd, the per-tenant tailnet node registry) that supervises one
workerd or Node process (or one microVM) per workload. Its correctness
rests on a small set of invariants: epoch-fenced leases as conditional
writes on a shared database whose clock is the lease clock, hosts that
fence themselves before their lease can be taken over, hash-chained audit
with intents written in the same transaction as the change, and
feature-gated placement with a declared version-skew window. Those
invariants are enforced where they should be and, unusually for a project
of this age, each has a named test and a chaos loop behind it.

The weak points are structural, not conceptual: one process per host for
every tenant's nodes with no panic isolation (and, by default, mgmt in the
same process); a per-heartbeat query fan-in (N+1 lease lookups per host
per second) that has never been measured; a reaper that scans every live
object on every replica every 10 s; three god objects (`mgmt.Mgmt`,
`mgmt.SQLStore`/`Store`, `hostd.Host`) that are also the files every branch
conflicts in; platform self-observability limited to two mint histograms;
and a replica-consistency design that lives in a test ledger rather than
an ADR. None of these is "amateur hour"; several are the predictable next
walls, and the project's own loops already found and fixed the ones behind
them. Section 9 gives the verdict and the plan; section 10 the issue drafts.

## 1. Component and dependency map, as built

### 1.1 Binaries

| Binary | Role (as built) | Own packages | `tailscale.com/…` | `gvisor.dev/…` |
|---|---|---|---|---|
| `tw` | CLI, `tw up` supervisor, `tw dev`; embeds mgmt and hostd (`internal/mgmtd`, `internal/hostdrun`, `internal/inproc`) | 69 | 214 | 46 |
| `tw-hostd` | host agent; links netd as a library (one registry per tenant) | 48 | 207 | 46 |
| `tw-mgmt` | control plane (`/v1`, `/mcp`, admin UI, upgrade runs) | 38 | 207 | 42 |
| `tw-netd` | test harness only, not shipped (`cmd/tw-netd/main.go:1-6`) | 12 | 207 | 42 |
| `tw-vmhelper` | root helper for Firecracker (uffd, jailer, netns); no tailscale | 1 | 0 | 0 |
| `tw-vz` | macOS Virtualization.framework runner | 3 | 0 | 0 |

(`go list -deps ./cmd/<x>`, counting import paths by prefix.) Every
tailnet-speaking binary carries the whole tsnet stack: a `tw` that only
runs `tw init` still links 214 tailscale packages.

### 1.2 Layering

Directionality is sound at the top level: `mgmt` imports neither `hostd`
nor `netd` (only the test helpers `hostd/fakemgmt` and `hostd/hostdtest`
import `mgmt`); `hostd` imports `netd` (library) and never `mgmt`;
`internal/mgmtd` composes `mgmt`+`netd`, `internal/hostdrun` composes
`hostd`+`netd`, and `internal/inproc` glues the two for single-process mode.

Inversions, where a "leaf" `internal/*` package depends on a large one:

- `internal/tsapi` → `netd` (`internal/tsapi/mint.go:30-37`: `Minter`
  implements `netd.KeySource`). `tsapi` has fan-in 12; anything that wants
  the Tailscale API client pulls `netd` and tsnet with it.
- `internal/features` → `hostd/bundle`, `internal/compatflags` →
  `hostd/bundle`, `internal/version/protocols` → `hostd/vm/helperapi`
  (mild: `hostd/bundle` and `helperapi` are themselves leaf-like, fan-in 7
  and 5).

Fan-in (non-test importers in the module): `netd` 12, `internal/version`
12, `internal/tsapi` 12, `internal/container` 9, `internal/oci` 7,
`hostd/bundle` 7, `mgmt` 6, `hostd/mgmtapi` 6.

### 1.3 netd as a library: consequences

ADR-005 and RFC §4.1–4.2 designed `netd[tenant]` as one process per
(tenant, host) supervised by tw-hostd. As built it is a Go library: one
`netd.Registry` per tenant inside the tw-hostd process (As built, row
"§4.1, §4.2"; `docs/footprint.md:17-19`). With `tw up`'s default
`"mode": "single"`, mgmt runs in that same process (`docs/footprint.md:
10-19`, `cmd/tw/up.go:1184` wiring the embedded host through
`inproc.NewClient`).

- **Failure domain.** No `recover()` exists in `hostd`, `netd`, `mgmt`,
  `internal/hostdrun` or `internal/mgmtd` (the only two are in the root
  helper: `hostd/vm/helper/recover_linux.go:15`, `uffd_linux.go:106`). A
  panic in any goroutine serving one tenant's node ends the process, and
  with it every tenant's nodes on the host and, in single mode, the control
  plane. Kills, mints and deploys stop cluster-wide until the service
  manager restarts `tw` (`cmd/tw/supervise_exit.go:1-7`: systemd
  `Restart=on-failure`, LaunchAgent `KeepAlive{SuccessfulExit=false}`); a
  `tw up` started without `--service` is not restarted at all.
- **Restart granularity** is the whole host agent. Nodes rejoin from saved
  state (RFC §9: ~3.9 s p50 per node, ≈11 nodes/s per process, so 500
  nodes ≈ 45 s), and every workload's workerd is restarted
  (`hostd.Host.Close` stops all workloads, `hostd/host.go:655-695`).
- **Memory** is shared and uncapped per tenant: RFC §9 measured 2.5–3.2 MB
  RSS per idle node and ~8 MB with 50 visible peers; the host advertises a
  node capacity of RAM/4 at 8 MiB per node, 50–1000
  (`docs/limits.md`, "Hosts"). A noisy tenant's nodes compete with
  everyone's inside one Go heap.

The trade (fewer processes, one tsnet stack, in-process same-host hops
`netd/samehost.go`) is real and is documented in As built; the shared-fate
consequence is not written down anywhere, and nothing in `security/
THREAT-MODEL.md` or `docs/security-model.md` "Availability between tenants"
mentions a panic as a cross-tenant availability event.

### 1.4 Reach into tailscale.com and gVisor internals

Direct imports (non-test): `tsnet`, `client/local`, `ipn`, `ipn/ipnstate`,
`tailcfg`, `tailcfg/nodecap`, `client/tailscale/apitype`, `envknob`,
`health`, `net/tsaddr`, `wgengine/filter`; plus `derp/derpserver`,
`net/stunserver`, `tstest/integration/testcontrol` in `netd/nettest`.
The semi-internal ones:

- `netd/registry.go:1058` sets `TS_DISABLE_PORTMAPPER` through
  `envknob.Setenv` (process-global, so it applies to every tenant's nodes
  and to mgmt's node in single mode).
- `netd/rejoin.go:27-28` and `netd/rejected.go:119` read
  `health.LoginStateWarnable` arguments and string-match `"NodeKeyExpired"`.
  A wording change upstream silently turns a "re-mint" decision into a
  retry loop; there is no compile-time signal.
- `netd/samehost.go:12` uses `wgengine/filter` to evaluate the tailnet
  policy in-process for same-host hops.
- `internal/tssvc` relies on `ListenService`'s fallback-handler ordering
  (`docs/services.md`, "How it works", steps 1–3) to keep the caller's real
  address on Service flows.
- `hostd/vm/vnet.go` (17 sites), `vnet_dgram.go`, `vnet_linux.go` build a
  userspace gVisor netstack as the host-side NIC for microVMs; `netd`
  uses `gonet` adapters.

`go.mod` pins `tailscale.com v1.107.0-pre` (a main-branch commit) with a
comment that says why and when to un-pin; issue #738 (stock clients cannot
complete a WireGuard handshake with tailworks nodes on Headscale; nothing
in CI caught it) is the concrete cost of running ahead of a tag with no
mixed-client test in CI. The nightly `e2e-headscale` is the only
mixed-version check and it runs tailworks against Headscale, not stock
clients against tailworks nodes.

### 1.5 Hotspot files

| File | Lines | Why it is hot |
|---|---|---|
| `mgmt/service.go` | 3487 | `Mgmt` methods for tenants, deploy, heartbeat, reap, audit ingest |
| `mgmt/sqlstore.go` | 2001 | baseline DDL + most `Store` methods |
| `mgmt/v1.go` | 1722 | `/v1` route table and authz wiring |
| `hostd/containers.go` | 1187 | ADR-032 containers |
| `hostd/workload.go` | 1146 | deploy / stop / fence of a workload |
| `hostd/telemetry.go` | 1118 | ADR-045 phase 1 |
| `hostd/host.go` | 958 | `Host` struct, Start/Close, heartbeat loop |
| `hostd/http.go` | 893 | hostd's local HTTP (hostapi, push, status) |

AGENTS.md rule 4 already names most of these as merge hotspots; section 5
proposes seams.

## 2. Invariant catalogue

| ID | Invariant | Enforced | Tested | Gap |
|---|---|---|---|---|
| A1 | Lease epochs are monotonic; a lease has one holder or none; take-over only after expiry, by one conditional write | `mgmt/sqlstore.go:1650-1671` (`AcquireLease`: `INSERT … ON CONFLICT … WHERE expires_at < now OR holder = me OR holder = ''`), `:1673-1682` (`RenewLease` iff holder+epoch), `:1684-1697` (`ReleaseLease` keeps the row), `:1699-1712` (`MoveLease` epoch+1 in one `UPDATE … WHERE holder=from AND epoch=?`) | `TestLeaseFencing`, `TestLeaseAcquireRace`, `TestLeaseMove`, `TestLeaseSince` (`mgmt/store_test.go`), `TestRedeployAfterLeaseExpired` | none found |
| A2 | Every host write about an object, pool node, container or store is fenced by (lease, holder, epoch) inside the same transaction | `mgmt/sqlstore.go:1569-1587` (`checkFence`, `FOR SHARE` on Postgres), callers `:1359`, `:1372`, `:1590`, `mgmt/sqlstore_containers.go:30`; `mgmt/v1.go:123` `requireLease` | `TestRT3_HostWritesAreLeaseBound`, `TestAuthzH2ReadyIsFenced`, `TestStoresFence`, `TestQueuesFence`, `TestMM_F9_AssignmentFence` | epoch 0 means "any epoch" (`:1581-1583`), deliberately binding the holder only; documented in the comment, not in ADR-028 |
| A3 | A host stops serving stateful workloads before its namespace lease can be taken: `FenceAfter` (30 s) + margin < `NamespaceLeaseTTL` (45 s) | `hostd/host.go:410-416` (`DefaultFenceAfter` 30 s, `MaxFenceAfter` 40 s), `:437-441` (refuses larger), `:739-747` (self-fence on heartbeat loss, monotonic since the heartbeat *left*, `:729`), `mgmt/types.go:47` | `TestFenceBelowLease` (`hostd/fence_test.go`), `TestPartitionFenceAgreesWithADR028` (`e2e/docluster`), `TestMM_S3_StallLongerThanLease`, `TestStallFence*` | the full set of timing relations is spread over five files and linked only by comments (see §7 and draft A-05) |
| A4 | Every lease, liveness and expiry decision uses the store's clock, not the replica's | `mgmt/service.go:331-337` (`now()` → `StoreClock`), `mgmt/storeclock.go:32-110` (`dbClock` samples `clock_timestamp()` every 5 s and extrapolates), `:118-119` (`MaxClockOffset` 2 s, `MaxClockSyncAge` 30 s) | `TestDBClockExtrapolates`, `TestStoreClockPostgres`, `TestStoreClockSQLite`, `TestMM_S8_ClockSkew`, `TestMM_H10_LeaseClockSkew`, `TestKVTTLAfterClockStepBack` | skew is reported (`/v1/status.clock`, F2 in mm LEDGER), never gated: a replica 20 s off keeps serving. Safe because decisions use the DB clock; the residual local-clock path is `mgmt/throttle.go:19` (`realClock`) |
| A5 | A kill is durable: tombstone, node reset, device delete and the audit record survive a replica crash | `mgmt/sqlstore.go:399-400` (`revocations`), `mgmt/service.go:709-713` (heartbeat `RevokeObjects` for `RevocationWindow`), durable device deletes (mm F10/F21), audit intents in the same tx (`mgmt/auditoutbox.go:11`, `mgmt/sqlstore.go:404-405`, `:711-766`) | `TestMM_H06_KillPushAcrossReplicas`, `TestMM_H07_DeviceDeleteLostOnCrash`, `TestMM_S10_KillStorm`, chaos I6/I7 | none found at this layer; kill *latency* claims are the security ledger's (RT-07) |
| A6 | The host audit chain never silently loses a record; truncation and tampering are detectable; retention keeps the chain verifiable | `mgmt/service.go:3106-3215` (`IngestAudit` verifies hash, prevHash link, hostSig; a restart is stored as a new segment, never spliced), `mgmt/audit.go:103` (`VerifyChain`), `hostd/host.go:634`, `:689` (head resume/save), `mgmt/retention.go:8-30` | `TestAuditChainAcrossRestart`, `TestAuditChainTamper`, `TestAuditChainTruncateAndRelink`, `TestAuditPruneKeepsChainVerifiable`, `TestRT3_H03_AuditFloodKeepsHostRecordsAndChain`, chaos I7 | host records between flushes (one per 1 s tick, `hostd/host.go:757`) die with a SIGKILLed host; the chain shows a segment boundary, so this is visible, not silent |
| A7 | Worker secrets are released only to the lease holder at the current epoch | `mgmt/secrets.go:219-236` (`ReleaseSecrets`: 409 `lease_lost` unless holder+epoch+unexpired), `hostd/deploylease.go:13-46` (renew then retry once) | `TestMM_H24_SecretWritesAcrossReplicas`; hostd deploy-lease tests | none found |
| A8 | Platform-store journal appends are ordered (conditional on head) and an unapplyable entry degrades the store rather than diverging it | `mgmt/sqlstore_stores.go:15-26` (`errStoreConflict`), `mgmt/storedegraded.go:1-14` | `TestStoresFence`, `TestStoresReplicated`, `e2e/dataplane` ledgers | design question #38 / ADR-060 (open) |
| A9 | Placement only lands a deployment on a host that offers its features and is in the skew window; replicas more than one line apart refuse to run together; contract migrations wait for older replicas | `mgmt/placement.go:107-128`, `:386`, `mgmt/placement_service.go:161-162`, `:193`; `internal/version/skew.go:5-80`; `mgmt/migrations/README.md` ("Contract") | `TestHostVersionSkew`, `TestMM_F2_SkewGate`, `TestContractMigrationsWaitForOlderReplicas`, `e2e/upgrade` | `e2e-upgrade` runs only in `release.yml`, not nightly; guest/helper protocol skew is a warning only (`mgmt/upgrades.go:319-320`) |
| A10 | A pool node is assigned to at most one object | `mgmt/sqlstore.go:1405-1416` (conditional `UPDATE … WHERE status=ready AND stable_node_id=?` → `ErrPoolGone`), `:1372` (`TransferPool` fenced) | `TestPoolNodeAssignment`, `TestPoolClaim`, `TestStalePoolNodesKilledOnMove`, chaos I3 | none found |
| A11 | Node keys are single-use, preauthorized, short-lived; a warm key is taken exactly once | `internal/tsapi/mint.go:36-37` (300 s, preauthorized, not reusable), `mgmt/warmkeys.go:21-34` (invariants), `TakeWarmKey` conditional write | `TestStoreWarmKeyTakeOnce`, `TestWarmKeyPool`, `TestWarmKeyRefillRespectsThrottle`, `TestMM_H02_DoubleMint`, chaos I3 | none found |
| A12 | Exactly one replica advances a fleet upgrade run, and the run survives the CLI and the replica | `mgmt/upgrades.go:7-13` (durable run, lease `upgrade/<id>` per step) | `mgmt/upgrades_test.go`, `e2e/twupgrade` (`TestJoinedHostFleetUpgrade`) | none found |
| A13 | Tenant object quota and spawn budget hold across replicas | counted inside the insert transaction (`CreateObjectChecked`, `mgmt/sqlstore.go:1359`; mm F14/F17) | `TestMM_H04_SpawnBudgetRace`, `TestMM_H16_TenantQuotaRace`, chaos I5 | none found |
| A14 | Replicas sharing a store share custody; file custody is never shared | `mgmt/replicas.go:47-70` (`replicaConflict` on custody fingerprint), `:26` (`ReplicaLiveTTL` 30 s, refreshed per reap tick) | `TestMM_H11_FileCustodyPerReplica`, `TestMM_H01_StartupAdvisoryLock` | `ReplicaLiveTTL` (30 s) vs `ReapInterval` (10 s) is "keep well below" by comment only |
| A15 | Host liveness is a heartbeat within `HostLeaseTTL` (10 s); the reaper kills `ttl_expired`, `parent_dead` and orphaned pool nodes with one kill per object across replicas | `mgmt/types.go:48`, `:203`; `hostd/timing_defaults.go:10` (1 s); `mgmt/service.go:2995-3030`; conditional kill (mm F15) | `TestPoolReapReason`, `TestPoolReapUnjoined`, `TestChildLedgerReapsSurvivors`, mm H09 | the reaper has no blast-radius guard (§3 row 18) |

## 3. Failure-mode analysis

| # | Failure | Detection | Behaviour | Impact | Covered by | Gap / recommendation |
|---|---|---|---|---|---|---|
| 1 | mgmt process down (single replica, the `tw up` default) | hostd `heartbeat failed` warnings; `tw status` fails | stateless workloads keep serving (`noFence`, `hostd/workload.go:56`, `:86-91`); stateful ones fence after 30 s (`hostd/host.go:739-747`); no creates, spawns, mints, deploys | availability of stateful workloads after 30 s; no data loss | `TestMM_S2_RandomKills` (replicas), `TestMM_S3_StallLongerThanLease`, hostd fence tests | by design (ADR-028 §3). A mgmt restart that takes >30 s (slow `tw upgrade`, large migration) stops every stateful workload; `tw upgrade` doesn't say so. Rec: state it in upgrading.md and have `tw upgrade` print the expected downtime class |
| 2 | Postgres unreachable from one replica | `503 store_unavailable` + `Retry-After` (mm H18); ServiceGate withdraws the VIP after 3 failed checks (`docs/services.md:307-311`, `mgmt/svcgate.go:16-27`) | hosts' pooled connections move to another replica | brief errors on that replica | `TestMM_S4_PostgresPartitionOneReplica`, `S6`, H19 (bounded pool, `mgmt/sqlstore.go:40-56`) | none new |
| 3 | Postgres down or failing over for every replica | every write fails; `/v1/status.clock.ok=false` after 30 s (`MaxClockSyncAge`) | hosts fence stateful workloads after 30 s | cluster-wide stateful outage if failover > 30 s; `MaxFenceAfter` 40 s is a hard ceiling (`hostd/host.go:416`) | `TestMM_S5_PostgresRestart` | postgres.md doesn't state the database RTO the design assumes (< 30 s). Rec: document; point at `"fence": "never"` for workloads that prefer availability |
| 4 | SQLite locked or corrupt | `busy_timeout` 10 s, one connection (`mgmt/sqlstore.go:60-66`) so no `SQLITE_BUSY`; corruption surfaces as open/query errors | restore from `tw backup` (`VACUUM INTO`) + restore fence bumps every epoch (`mgmt/sqlstore_upgrades.go:157-200`) | downtime; data since the backup | `TestBackupRestore`, `TestRestoreFence`, `TestMigrateStoreCopy` | no `PRAGMA quick_check` on open; `tw doctor` has `data_disk`/`storage` but no store integrity probe. Rec: quick_check at start and in doctor |
| 5 | Host partitioned from mgmt, not from the tailnet | hostd log; mgmt sees `last_seen` age; `tw ls` placement reason | stall fence refuses new stateful requests (`hostd/stallfence.go:13-39`), self-fence at 30 s closes nodes first (`hostd/fencedrain.go:10-25`), stateless keep serving; takeover is guarded (`--force-takeover`, ADR-028 §3) unless replicated to a bucket (`mgmt/dofailover.go:1-48`) | stateful unavailability; without a bucket a move starts objects empty and the old copy is discarded on return (`docs/hosts.md:116-128`) | `TestMM_S11_HostFailover`, `TestPartitionFenceAgreesWithADR028`, `TestPartitionNotKill`, `TestAutoFailover`, `TestStallFence*` | data-loss semantics are documented and are #834's subject; no gap found |
| 6 | Host loses Tailscale control (DERP-only / control down) | netd health warnables | existing flows continue; new joins and re-mints fail (`bootstrap_failed`; RFC §9 table) | creates stall | `TestRejoin*`, `e2e-headscale` | no e2e injects control loss on a running host (`e2e/dataplane/nemesis_test.go` has `moveTo`, `takeover`, `between` only). Rec: a control-blackhole nemesis |
| 7 | Clock skew DB ↔ replica, or host ↔ mgmt | `/v1/status.clock` (`mgmt/storeclock.go:133-156`), log on change | decisions use the DB clock (A4); host fencing is monotonic | none while the DB clock is reachable | `TestMM_S8_ClockSkew`, `TestMM_H10_LeaseClockSkew` | none |
| 8 | Disk full on a host | `tw doctor data_disk`; capacity vector in heartbeats (`hostd/capacity.go:111-112`) | workerd spawn failures count as exits → crash loop with backoff (`hostd/restart.go:177`, `:30-47`); DO writes fail inside workerd | tenant errors; audit spill and logs behaviour untested | none | Rec: an ENOSPC nemesis on `DataDir` and a documented behaviour (draft A-09) |
| 9 | Disk full on mgmt | SQLite write errors → 5xx | audit intents fail closed with the change (same tx) | hosts fence after 30 s | none | as above, on the store directory |
| 10 | workerd / Node crash loop | `tw ls` shows `crashloop` with attempt count and log tail (`hostd/restart.go:77-90`) | 200 ms → 5 min backoff, never gives up after first health; 3 restarts then `failed` before first health (`:30-47`) | that workload only | `TestRestartBackoff`, `TestWorkerdCrashRecovery`, `TestWorkerdStuckSocketCrashLoop`, `TestHostdRedeployAndCrash` | none |
| 11 | Host reboot or SIGKILL mid-deploy | — | `objects.json` is versioned (`hostd/objects.go:31`, `:652-668`), nodes rejoin from state, assignments re-applied at the first tick, audit head resumed (`hostd/host.go:634`); a stale map re-mints instead of joining fresh (`hostd/objects.go:623`) | brief unavailability | `TestAuditChainAcrossRestart`, `TestUpstreamCrashRestartKeepsNodeID`, `e2e/twupgrade` | `objects.json` is written at 13 sites, not atomically with node state dirs; the re-mint fallback covers it. none |
| 12 | Two mgmt replicas on different versions | `/v1/status.versions`, `Tw-Version` header | N and N−1 may roll together; one line apart refuses to start (`internal/version/skew.go:73`); contract migrations wait | none inside the window | `TestMM_F2_SkewGate`, `TestContractMigrationsWaitForOlderReplicas`, `e2e/upgrade` | `e2e-upgrade` is a release-time gate only |
| 13 | Host beyond the skew window | `409 version_skew` at registration; `status.versions.skewed` | keeps running what it has; placement skips it (`docs/upgrading.md:19-23`) | none | `TestHostVersionSkew` | none |
| 14 | DO bucket outage or latency | `tw status` store degraded; `deployment_do_replication` | #696 (stateless Worker goes down with the bucket), #697 (20 s node lease after a crash) | known | `TestBucketOutage`, `TestUpstreamBucketOutageDegrades`, `TestCommitLatency` | tracked in #696/#697 |
| 15 | Snapshot-base rotation failure (microVM) | vmhelper logs | — | — | `e2e-vm`, `e2e-vz` (manual) | belongs to ws-processes; not assessed here |
| 16 | Warm-key exhaustion or mint throttle | `tw.mint.*` histograms (`mgmt/metrics.go:26-33`), `tw status` warm-key counts | cold mint behind the shared per-tenant throttle (`mgmt/warmkeys.go:29-33`) | slower creates | `TestWarmKeyRefillRespectsThrottle`, `TestMM_H03_ThrottlePerReplica`, `TestMM_S9_HotTenant` | none |
| 17 | Audit chain `BrokenAt` | `tw audit`, `/v1/audit` verification | reported, never hidden (RT3-03 fixed) | forensic | A6 tests | no push notification path; operators must look (§8) |
| 18 | Reaper misfire (a bug in `poolReapReason`, TTL math or parent lookup) | audit `kill` records by `tw-reaper` | `Reap` kills with cascade, on every replica, every 10 s, over every live object of every tenant (`mgmt/service.go:2995-3030`) | **blast radius: all tenants**; devices deleted | `TestPoolReapReason`, `TestPoolReapUnjoined`, mm H09 | no safety valve: cap kills per pass (or refuse a pass that would kill > N % of live objects) and log loudly (draft A-07) |
| 19 | Tenant purge or workload forget half-done | heartbeat lists pending purges until acked (`mgmt/service.go:712-716`, `mgmt/tenantpurge.go:141-160`, `mgmt/workloadforget.go:170-195`) | custody deletes before the tx so a rerun is safe (`status/forget-clears-stores.md`) | none | mgmt unit tests | a host that never returns keeps the purge pending forever; harmless. none |
| 20 | Panic in the host agent (any tenant's node, netd, telemetry) | process exit, service-manager restart (`cmd/tw/supervise_exit.go:1-7`) | every tenant's nodes and workloads restart; in single mode mgmt too (§1.3) | **cross-tenant availability**; no restart without `--service` | none (no fault-injection for panics) | draft A-01 |

## 4. RFC / ADR drift

### 4.1 ADR statuses that no longer describe the code

| ADR | Says | Code | Fix |
|---|---|---|---|
| ADR-004 (node core) | Proposed; "keep it swappable for tailscale-rs" | Go tsnet is the only core; `netd` reaches into `ipn`, `health`, `wgengine/filter` (§1.4), so swappability is gone | mark Accepted (Go) or Superseded, and drop the swappability claim |
| ADR-018 (setec custody) | Proposed; per-object DEKs, thundersnap lease pattern | setec is an optional custody backend; there is no per-object DEK; DO replication is unencrypted by tailworks (ADR-056 "the bucket's encryption at rest", As built row "§4.2, §4.8, §15") | mark Partially adopted / Superseded by ADR-024 + ADR-056 and say what the custody key does protect |
| ADR-007 (Firecracker isolation) | "Accepted in direction"; microVMs are *the* isolation | process tier is the default (ADR-023); microVM is opt-in per workload (As built row "§1, §4.8") | amend the status line; ADR-023 should say it amends ADR-007 |
| ADR-005 (one node per workload; mgmt plane + tenant data planes) | netd is a per-tenant process | netd is a library in tw-hostd (§1.3) | add an "As built" paragraph with the shared-fate consequence |
| ADR-060 (platform stores off mgmt) | "Not built yet; the order of work is REC.11 …" (`docs/design/adr/060-platform-stores-off-mgmt.md:6`) | store retire / rejournal migrations exist (`mgmt/migrations/202612110300_store_retire.sql`, `202612110800_store_rejournal.sql`) and INSTALL.md describes hand-over to the bucket as shipped ("What is durable where") | update the status to what is built |
| ADR-028 §3 | 15 s lease / 9 s fence in the context; re-decided | 45 s / 30 s, heartbeat 1 s since #489 (`hostd/timing_defaults.go:10`) | the ADR carries the update; the RFC §4.9 row is right. none |
| ADR-041 | "Not built" items at `:335` (plan from the catalog), `:381` (automatic rollback, store copy), `:527-533` (`e2e-upgrade` against Headscale) | store copy *is* built (`mgmt/storecopy.go`) | strike the store-copy item |
| ADR-045 | phases 2–3 "not built and remain proposals" | still true | none; but §8 shows the platform's *own* metrics are thinner than phase 1 implies |
| ADR-029 | `:181` "is not built" (tsidp) | still true | none |

The As built table header says "(v0.2.0)" and "on master since"; master is
0.7.0 and the table has been kept current (rows for ADR-056, ADR-060,
containers, internet egress). Retitle it "As built (master)" with a date.

### 4.2 Decisions visible in code with no ADR

The multi-replica design is the largest one. ADR-011 says "stateless
controller replicas; no Raft" and ADR-028 says "the database is the lease
clock". Everything that made replicas actually safe is recorded as F-rows
in `e2e/multimgmt/LEDGER.md` and in code comments, not in an ADR:

- replica registry with custody fingerprint and `ReplicaLiveTTL`
  (`mgmt/replicas.go:14-26`, `:47-70`; mm F6);
- the store clock (`mgmt/storeclock.go:32-110`; mm F1) and skew reporting
  (F2);
- the durable audit outbox: intents in the change's transaction, drained by
  the reaper tick (`mgmt/auditoutbox.go:11`, `mgmt/service.go:297`; mm F22);
- durable device deletes claimed by one replica (mm F10, F21);
- shared registration throttle in the store (mm F7);
- host-reported deployment status in the store, not per replica (mm F13);
- mint claims (`pending → minting`, stale-claim takeover; mm F3) and warm-key
  pools (`mgmt/warmkeys.go:1-34`);
- one-replica-at-a-time refills and upgrade steps by store lease
  (`mgmt/warmkeys.go:34`, `mgmt/upgrades.go:7-13`).

Smaller decisions with an issue but no ADR: the restart policy
(`hostd/restart.go:15-29`, #43), the stall fence (`hostd/stallfence.go:
13-39`, #501), the fence-drain order (`hostd/fencedrain.go:10-25`, #572,
#653), audit retention (`mgmt/retention.go:8-30`, #120), tenant purge
(`mgmt/tenantpurge.go`, #107) and workload forget (`mgmt/workloadforget.go`,
#840), custody migration (`mgmt/custodymigrate.go`, #295), the SQLite →
Postgres copy and restore fence (`mgmt/storecopy.go:34-49`). Each is
well-commented at the code; none is findable from `docs/design/adr/README.md`.

### 4.3 RFC §13 open questions

Ten questions, dated 2026-11-07. #1 is partly answered (limits.md,
"Registration rate"). #9 (Aperture reading `actingFor`) is moot while OBO
is "Not built" (As built row "§4.6, §6"). #10 (WD-1…WD-4 upstream hooks) is
overtaken by ADR-056's use of workerd cluster mode. The rest (#2–#8:
Tailscale API rate limits, propagation SLOs, OAuth scope to tagged devices,
re-attach speed, shared DERP, Tailnet Lock, ACME rates) are still open and
still matter for the per-object-node bet (#114). Rec: move them to an
issue each, or to a "Known unknowns" section that names what would answer
them, and delete §13.

## 5. Complexity and modularity

### 5.1 Numbers

| Measure | Value | Source |
|---|---|---|
| `mgmt` package (non-test) | 142 files, 32,874 lines | `ls mgmt/*.go` |
| `hostd` package (non-test) | 102 files, 19,437 lines | |
| `mgmt.Mgmt` methods | 337 | `grep -c '^func (m \*Mgmt)' mgmt/*.go` |
| `mgmt.SQLStore` methods | 196 | |
| `mgmt.Store` interface methods | 68 | `type Store interface` |
| optional store interfaces discovered by type assertion | 21 distinct (`upgradeStore` ×8 sites, `warmKeyStore` ×5, `workloadForgetStore`, `tenantPurgeStore`, `poolStore`, `StoreClock`, `auditPruner`, `queueStore`, …) | `grep -o 'm\.store\.([A-Za-z]*)' mgmt/*.go` |
| `hostd.Host` methods / fields | 249 / ~50 | `grep -c '^func (h \*Host)'`, `type Host struct` |
| `h.mu.Lock()` sites in `hostd` (one mutex) | 159 | |
| `m.mu.Lock()` sites in `mgmt` | 50 | |
| dialect branches in the store (`s.q`, `forUpdate`, `forShare`, …) | 29 | `mgmt/sqlstore.go:22` `type dialect int` |
| `//go:build` files (non-test) | 63 suffix files; `linux` 48, `darwin` 10, `!linux` 9; `hostd/vm` 13, `internal/procsb` 10, `cmd/tw` 9 | |
| `/v1` operations | 124 (`api/openapi.yaml`, 7,712 lines) | |
| test code | mgmt 22.0k lines (140 files) vs 62.0k src incl. subpackages; hostd 31.6k vs 61.1k; netd 6.0k vs 7.3k; cmd/tw 18.4k vs 31.5k | `find … -name '*_test.go'` |
| `flaky-test` issues | 44, all closed; nearly all "no_host / timeout on a loaded runner" | `gh issue list --label flaky-test --state all` |

### 5.2 What is good here

- **One store, one dialect switch.** SQLite and Postgres share `SQLStore`;
  differences are 29 small `s.q()`/`forUpdate()` sites, not two
  implementations. Migrations are timestamped SQL with dialect variants,
  expand-only by default, and a `-- tw:contract` marker that raises the
  store's minimum binary version (`mgmt/migrations/README.md`;
  `TestMigrationFiles`, `TestContractMigrationsWaitForOlderReplicas`).
- **Spec-first API** with generated server, client and contract doc and a
  drift test (`make api`, `TestClientOperationsDrift`; AGENTS.md rule 2).
- **Features and skew are data**, not version arithmetic
  (`internal/features/features.go:23-78`, `internal/version/skew.go`).
- **Tests and time**: the 44 flaky-test issues were closed by moving
  in-memory logic under `testing/synctest` and clock-driven logic behind
  `SetClock`, then written into AGENTS.md ("Tests and time"). That is the
  right fix, and it is institutionalised.
- **Two chaos loops with ledgers and invariants**: multimgmt (25 scenario
  tests plus `TestMM_Soak`, invariants I3–I9, 24 H-rows resolved) and
  dataplane (nemesis + per-area ledgers, 28 `dataplane-chaos` issues, all
  closed).

### 5.3 What costs every change

1. **`mgmt.Mgmt` and `hostd.Host` are god objects.** 337 and 249 methods
   on one receiver; `Host` guards ~50 fields with one mutex at 159 sites.
   Every feature touches `service.go`/`host.go`, which is exactly the
   merge-conflict pattern AGENTS.md rule 4 documents. Seams with low merge
   risk (new files, one field each in the struct):
   - `hostd`: move purge/forget state (`tenantPurge`, `workloadPurge`,
     `statusUnassigned`, `hostd/host.go:400-408`) behind one `purger`
     component with its own mutex; move the heartbeat body builder
     (`heartbeatRequest`, `host.go:779-800`) and `tick` into
     `hostd/heartbeat.go`.
   - `mgmt`: `ReportHostStatus`/`resolveLease` (`service.go:657-740`) into
     `mgmt/heartbeat.go`; the reaper tick body (`service.go:285-307`) into
     `mgmt/reaper.go`.
   These are moves, not redesigns; `gofmt`-stable and reviewable.
2. **`Store` is 68 methods plus 21 optional interfaces.** Every
   `m.store.(someStore)` is a feature that silently disappears when the
   assertion fails (a fake, a future backend, a refactor that renames a
   method). Nothing checks that `*SQLStore` satisfies all 21. Rec: a
   compile-time assertion block listing every optional interface
   (`var _ upgradeStore = (*SQLStore)(nil)` …) now, and fold them into
   `Store` (or one `StoreExt`) when the fakes are updated.
3. **Layering inversions** (§1.2): define `KeySource` next to its
   implementer (`internal/tsapi`) or in a tiny `internal/keysource`, and
   have `netd` depend on that; `features`/`compatflags` should take the
   bundle fields they need as parameters rather than import `hostd/bundle`.
4. **Build-tag surface** is concentrated where it belongs (`hostd/vm`,
   `procsb`, `tw-vz`, `guestd`) and CI vets every tag (`ci.yml` header).
   The nine tagged files in `cmd/tw` (`doctor_*`, `host_setup_*`,
   `upgrade_flush_*`) are the ones most likely to rot on the platform a
   contributor does not run. Nothing to change beyond keeping
   `make lint`'s per-tag vet.
5. **Test architecture.** Unit coverage is dense (test lines ≈ 35–80 % of
   source by package). What only e2e proves: cross-replica consistency
   (`e2e-multimgmt`, Docker Postgres), DO replication (`e2e-do-cluster`,
   Docker), upgrades (`e2e-upgrade`, release only; `e2e-tw-upgrade`
   nightly), the microVM tier (`e2e-vm`/`e2e-vz`, manual), real tailnets
   (`e2e-real`, `e2e-public`, credentials). Two Makefile suites run nowhere:
   `e2e-pg-socket` and `e2e-dataplane-vm`. The nightly runs 19 targets
   (`nightly.yml`); `e2e-upgrade` is the one architectural gate that waits
   for a release.

## 6. Data and state

### 6.1 Where state lives

| Concern | Store | Tenant scoping |
|---|---|---|
| tenants, hosts, deployments, objects, leases, revocations | `mgmt.db` / Postgres: `tenants`, `hosts`, `deployments`, `objects` (`UNIQUE (tenant_id, workload, namespace, name)`, `mgmt/sqlstore.go:364-388`), `leases` (name is `<tenant>/<workload>`, `mgmt/types.go:270`), `revocations` | `tenant_id` column, or tenant in the key |
| audit | `audit` (chain, seq; `tenant_id` default `''`), `audit_heads`, `audit_outbox`, `audit_checkpoints`, `audit_workloads` | per chain (host or mgmt); tenant is an attribute, not a key |
| platform stores (KV, D1, R2 index) | `stores` (PK tenant, workload, kind, name), `store_entries` (PK incarnation, seq; `data` sealed) `mgmt/sqlstore_stores.go:15-23` | via the random `incarnation` of a tenant-scoped `stores` row |
| queues | `queues` (PK tenant, name), `queue_messages` (PK incarnation, id) `mgmt/sqlstore_queues.go:15-27` | same pattern |
| secrets, volume keys, OBO roots, warm keys, ID secret | custody (file AES-GCM or setec) by name `tw/<tenant>/…`; `custody_names`, `secret_choice`, `warm_keys` (PK tenant, key_id) | tenant in the name |
| replicas, releases, upgrade runs, public images, registry | `replicas`, `releases`, `upgrade_runs`, `public_images`, `registry_*` | global by design |
| tenant throttle, container reservations, usage | `tenant_throttle`, `container_reservations` (UNIQUE tenant, workload, class, object) | tenant |
| mgmt files | `<state>/mgmt/`: `mgmt.db`, `custody/`, `id.secret`, `mgmt.key`, `replica.id`, `registry/`, `releases/`, `tsnet/`; `<state>/tw.json`, `loopback.json`, `join.env` (single use) | 0700 dir |
| host files | `<state>/hostd/`: `objects.json`, `approvals.json`, `public-creates.json`, `tenants/<t>/…` (node state, DO storage, instance dirs), `r2-gc.queue`, `pyodide/`, `upgrade/` (`hostd/*.go` `filepath.Join(h.cfg.DataDir, …)`) | per-tenant subdirs, 0700 |
| DO storage | host disk (`tenants/<t>/…`), or a per-workload encrypted volume on the microVM tier, or replicated to a DO bucket (ADR-056) | per workload |
| R2 bytes | `-r2-backend fs` on the host, or S3 | per tenant prefix |

Lookups by global ID (`GetObject` `mgmt/sqlstore.go:1449`, `GetDeployment`
`:1140`) leave tenant enforcement to the service layer (`mgmt/tenantscope.go`,
`v1.go`); that is ws-security-mgmt's to re-verify, not re-audited here.
IDs are a prefix plus 8 random bytes (`mgmt/service.go:339-343`); names are
unique per tenant+workload+namespace; public names are unique per tailnet
(`public_names`, invariant I7 in `security/LOOP.md`); MagicDNS collisions
between tenants are avoided by per-tenant name prefixes (ADR-043).

### 6.2 Lifecycle, retention, backup

- **Retention that exists:** audit (optional `AuditMaxAge`/`AuditMaxRecords`,
  default keep everything, `mgmt/retention.go:8-30`), request logs by age
  (`internal/obs/files_prune.go`, #120), bundles (`Config.BundleRetention`),
  retired journals 7 days (`purgeRetiredJournals`, `mgmt/service.go:301`),
  warm keys (30 min TTL), revocations (`RevocationWindow`).
- **Lifecycle that doesn't:** DO storage of undeployed or moved-away
  workloads stays on host disks (#834, open, `needs-decision`). Platform
  store `incarnation`s after a forget are deleted (#840 follow-up,
  `status/forget-clears-stores.md`).
- **Backup/restore.** `tw backup` (INSTALL.md "Back up a running install")
  is a careful design: `VACUUM INTO` for `mgmt.db` and each DO database
  through a read-only connection that shares workerd's locks, immutable R2
  blobs copied twice, a `backup.json` that says what is missing, and a
  restore fence that moves every lease and deployment epoch past anything
  a host could still hold (`mgmt/sqlstore_upgrades.go:157-200`,
  `TestRestoreFence`, `TestBackupRestore`, `TestBackupHostdWhileWriting`).
  It does not cover: microVM volumes, Node data dirs, **other hosts**.
  A fleet has no backup story beyond "run `tw backup` on each host", and no
  mgmt-driven backup run analogous to upgrade runs (draft A-10).
- **Migration tooling** (§5.2) is solid; `tw-mgmt migrate --from sqlite`
  copies a stopped install in one transaction and fences it
  (`mgmt/storecopy.go:34-49`).

## 7. Scalability and limits

### 7.1 The heartbeat fan-in (the first wall)

Every host heartbeats every second (`hostd/timing_defaults.go:10`, ADR-028
update of 2026-12-09) and the heartbeat doubles as the assignment poll
(`hostd/host.go:62`). Per host per second mgmt runs, in order
(`mgmt/service.go:657-721`, `hostd/host.go:723-759`):

| Step | Queries | Shape |
|---|---|---|
| `SetDeploymentStatus` per reported deployment | D | `UPDATE … WHERE` the value differs (mm F13) |
| `TouchHost` | 1 | `UPDATE hosts` |
| `RenewLease` per lease | L (≈ D) | `UPDATE leases … WHERE holder AND epoch` |
| `GetLease` per running container | C | `mgmt/containers.go:223` |
| `Revocations` | 1 | `SELECT … WHERE host_id AND created_at > ?` |
| `TenantPurges`, `WorkloadPurges` (+ `HasDeployments` per pending purge) | 2 (+P) | `mgmt/tenantpurge.go:151`, `mgmt/workloadforget.go:180-188` |
| `Assignments` | 1 + D | `latestDeployments` with a correlated `NOT EXISTS` over `deployments` (`mgmt/sqlstore.go:1163-1165`), then **`GetLease` per deployment** (`:1197`) |

About `6 + 3D + C` statements per host per second, two of them per-row
lookups that could be one join. There is no index for `latestDeployments`'s
anti-join beyond `deployments_tw (tenant_id, workload, created_at)`
(`mgmt/sqlstore.go:376`), which is adequate per workload but is evaluated
once per deployment row. For 50 hosts × 20 deployments that is roughly
3,000 statements/s on Postgres, inside a bounded pool (H19); when the pool
saturates, heartbeats queue, the host's 10 s tick context expires
(`hostd/host.go:725`), and after 30 s of expired heartbeats hosts fence
stateful workloads for a load problem, not a partition. `docs/limits.md`
has no row for hosts per mgmt, deployments per host, or heartbeat cost, and
nothing measures it (`e2e/regrate` measures node registration, not
heartbeats). Draft A-03.

Mitigations in order of cost: (1) one `SELECT … FROM deployments d JOIN
leases l ON l.name = d.tenant_id||'/'||d.workload WHERE d.host_id=?` for
`Assignments`; (2) a per-host "assignments version" (max `deployments.
created_at` + max lease epoch for the host) so an unchanged host gets a 304
and no row scan; (3) decouple the assignment poll from the 1 s heartbeat
(pushes already exist for kills and assignments, `hostd/host.go:566-585`,
so a 5–10 s poll is a safety net, not the delivery path).

### 7.2 The reaper (the second wall)

`Reap` runs on **every** replica every 10 s (`mgmt/service.go:198-199`,
`:285-307`), lists every live object of every tenant
(`ListObjects(ObjectFilter{Status: LiveStatuses})`, `:2996`), and for each
object with a parent does a `GetObject` (`:3007`). Indexes on `objects` are
`(parent_id)`, `(root_id, status)`, `(created_at, id)` and `(tenant_id,
created_at, id)` (`mgmt/sqlstore.go:387-388`, `:529-530`); a status-only
filter is a table scan. At 100k objects (100 tenants at the default quota)
each replica reads 100k rows every 10 s, plus one lookup per child. Kills
are deduplicated by the conditional kill (mm H09), so the cost is load, not
correctness. Rec (draft A-04): lease the reaper to one replica (the pattern
`warmkeys.go:34` and `upgrades.go:7-13` already use), add a partial or
`(status, created_at)` index, and page by `created_at`.

### 7.3 SQLite mode

One connection for reads and writes (`mgmt/sqlstore.go:66`), WAL,
`_txlock=immediate`, `busy_timeout` 10 s. Correct and simple; it means a
`tw up` control plane serialises every API call and every joined host's
1 s heartbeat behind one connection. INSTALL.md says to move to Postgres
for "more than a few hosts" without a number (`docs/INSTALL.md:702-708`).
WAL allows readers concurrent with the writer, so a small read pool is a
cheap extension if the measurement in A-03 shows the need; at minimum,
measure and publish the number of hosts a SQLite mgmt serves comfortably.

### 7.4 Known bets, correctly tracked

- **A node per object** (#114 open, ADR-006 amended with measurements):
  2.5–3.2 MB RSS idle, ~8 MB at 50 visible peers, O(N²) netmap under a full
  mesh (RFC §9). The mitigation is policy (objects must not see each
  other); `tw policy lint` for it is "not built" (RFC §9). Node capacity
  per host defaults to RAM/4 at 8 MiB per node, clamped to 50–1000
  (`docs/limits.md`, "Hosts").
- **mgmt as the KV/D1 journal** (#38 open, ADR-044 → ADR-060): every
  platform-store write is a mgmt round trip and a sealed `store_entries`
  row until a DO bucket takes over.
- **Per-tenant limits that exist**: 1000 live objects, 200 registrations
  per minute, spawn depth 3 / live 64, replicas ≤ 16, 64 MiB bundles
  (`docs/limits.md`); **that don't**: CPU, non-heap memory, request rate on
  the tailnet, new internet flows (#339) (`docs/limits.md`, "Limits that
  don't exist", each with its reason).

### 7.5 What breaks first at 10×

1. Postgres statement rate from heartbeats (§7.1), then false fences.
2. Reaper scans per replica (§7.2).
3. Tailnet device count and netmap size (control-plane limits, RFC §13 #1–#6
   still open).
4. SQLite single writer for `tw up` installs that grew hosts (§7.3).
5. mgmt journal write path for KV/D1-heavy apps (#38).
6. One Go heap per host for all tenants' nodes (§1.3).

## 8. Operability

### 8.1 What an operator can see

- **mgmt `GET /v1/status`** (`mgmt/service_v1.go` `Status()`): host and
  tenant counts, live hosts, object count, pending device deletes, `clock`
  {source, ok, offsetMs, syncAgeMs, message} (`mgmt/storeclock.go:133-156`),
  `replicas`, `versions` (incl. `skewed`). `GET /v1/healthz` exists and is
  exempt from the Host/Origin guard (`mgmt/server.go:501`); its semantics
  were not traced here. The Service VIP is withdrawn when `Status` fails
  three checks in a row (`mgmt/svcgate.go:16-27`, `docs/services.md:
  307-311`).
- **hostd `GET /v1/status`** on `hostd.sock` (`hostd/http.go:634`,
  `StatusView` `:753-780`): sandbox, tiers, objects, workloads (status,
  crashloop text), containers, worker-internet state and problem.
- **`/metrics`** on both nodes (`internal/obs/handler.go:12-19`,
  `docs/footprint.md:38`). mgmt's own registry holds exactly two
  histograms, `tw.mint.duration` and `tw.mint.stage.duration`
  (`mgmt/metrics.go:26-33`). The host registry's counters are tenant-facing
  (`tw.invocations`, `tw.do.wakeups`, `tw.public.rejected`,
  `tw.logs.dropped`, `tw.telemetry.export.*`). Nothing exports heartbeat
  age, fenced state, lease renew failures, crash-loop counts, store
  latency or errors, audit-outbox depth, reaper kills, pending nodes,
  clock offset, or replica count. The invariants in §2 are therefore
  invisible in a dashboard; they show only in logs and `/v1/status`.
- **Logs**: `~/.tailworks/logs/{supervisor,mgmt,hostd}.log`, `tw logs
  --component` (`docs/footprint.md:79`); `log/slog` in 48 files with
  structured keys; `tw audit` for the chain.
- **`tw doctor`** (`cmd/tw/doctor*.go`): binaries, bundler, workerd and
  `workerd_age`, sandbox enforcement, `host_sockets`, `side_channels`
  (Linux), `data_disk`/storage, containers, microVM prerequisites,
  `node_budget`, transport, mint mode.
- **Docs**: `docs/troubleshooting.md` (developer-first: `tw up` fails,
  first deploy, `identity_pending`, `peer_not_visible`), `docs/errors.md`
  (every error code with When/Fix), `docs/upgrading.md`, `docs/postgres.md`.

### 8.2 Upgrade and rollback

ADR-041/046 are built and tested at the right layer: durable, leased
upgrade runs (`mgmt/upgrades.go:7-13`), `tw upgrade` takes a control-plane
backup first (INSTALL.md), hosts self-upgrade from signed tarballs,
rollback is a new deploy of a stored bundle (ADR-046), `e2e-upgrade`
upgrades the newest published release to the candidate on the same state
(release gate), `e2e-tw-upgrade` exercises a `tw up` machine with signed
releases and rollback (nightly). Gaps: `e2e-upgrade` only at release time;
the expected stateful downtime of a mgmt upgrade longer than 30 s is not
stated (§3 row 1).

### 8.3 Gaps

1. **Platform SLIs** (draft A-06): a dozen gauges/counters on mgmt and
   hostd would make §2 observable.
2. **No push for platform events.** Notification webhooks exist for
   approvals only (ADR-047, `mgmt/notify.go`); a fenced host, a broken
   chain, clock skew, a crash loop and `version_skew` are all poll-only.
   Whether to widen ADR-047 to platform events or leave it to Prometheus
   alerting on §8.3.1 is a product call (draft A-08).
3. **Operator runbooks.** `errors.md` is the right shape (When/Fix) but is
   indexed by error code; there is no operator-first page indexed by
   symptom ("a host shows fenced", "deploy says lease_held", "store
   degraded", "chain BrokenAt", "replica refuses to start"). Each has a
   fix today, scattered across hosts.md, postgres.md, upgrading.md and the
   mm LEDGER. A `docs/operations.md` that links them is docs-only work.
4. **Store integrity probes** (§3 row 4).

## 9. Assessment

**Is the architecture amateur hour? No.** The evidence against the claim is
specific:

- The hard problem (one writer per stateful namespace across replicas and
  hosts that can be partitioned) is solved the standard way: epochs as
  fencing tokens issued by conditional writes on a shared store, the store's
  clock as the only clock for lease decisions, hosts that stop before their
  lease can be taken, and guarded moves when storage is local
  (`mgmt/sqlstore.go:1650-1712`, `mgmt/storeclock.go`, `hostd/host.go:
  410-441`, ADR-028). Each half has a test that asserts the ordering, not
  just the behaviour (`TestFenceBelowLease`,
  `TestPartitionFenceAgreesWithADR028`).
- The team ran chaos loops against its own control plane and data plane,
  found real races (double mints, throttle per replica, spawn-budget race,
  device deletes lost on crash, audit intents lost on crash, Postgres pool
  exhaustion, status per replica; mm H02–H24), fixed each with a
  conditional write or a durable intent, and pinned each with a named test.
  That is how mature systems get built; the ledger is the evidence.
- Upgrades have a release gate on real previous-release binaries, declared
  skew, expand/contract migrations with a minimum-version latch, and
  feature-gated placement.
- The documentation discipline is unusual: limits with a citation test,
  an ADR index test, an "As built" table that admits what differs, status
  per branch to avoid conflicts, and rules learned from eleven conflicted
  merges.

**What is weak**, in rank order of consequence:

1. **Shared fate in the host agent** (§1.3; §3 row 20): a panic anywhere
   takes every tenant's nodes, and the control plane in single mode, with
   no recovery boundary and no test that injects one.
2. **Unmeasured control-plane fan-in** (§7.1): N+1 lookups per host per
   second, with a failure mode (false fences under load) that looks like a
   partition.
3. **Reaper scans on every replica** (§7.2) with no blast-radius guard
   (§3 row 18).
4. **Three god objects** (§5.3) that are also the merge hotspots; and a
   `Store` whose capabilities are discovered by 21 runtime type assertions.
5. **Thin platform observability** (§8.1): two histograms on mgmt.
6. **The replica-consistency design is undocumented as design** (§4.2):
   it is correct and tested, and nobody can find it from the ADR index.
7. **Reach into tailscale internals on a pre-release pin** (§1.4) with no
   stock-client CI (#738 is the symptom).

**Merely undocumented**: ADR statuses (004, 005, 007, 018, 060), the As
built header, the timing-constant relations, the SQLite host-count
guidance, the database RTO assumption, operator runbooks.

### Two weeks

1. Compile-time assertions for the 21 optional store interfaces (A-11);
   `PRAGMA quick_check` on open (A-12).
2. Reaper safety valve: cap per pass, loud log (A-07).
3. Heartbeat benchmark: a `testing.B` or `e2e/regrate`-style measurement of
   statements per heartbeat and heartbeats/s per mgmt on SQLite and
   Postgres; publish in limits.md (A-03, first half).
4. Docs: ADR status fixes (A-13), As built header, timing relations in one
   place with one test (A-05), database RTO and upgrade downtime notes
   (A-14).
5. Decide A-01 (panic isolation) and A-08 (platform event notifications).

### Two quarters

1. Land A-03's batched `Assignments` and change-detection; lease the reaper
   (A-04); publish hosts-per-mgmt numbers for SQLite and Postgres.
2. Platform SLIs on `/metrics` (A-06) and an operator runbook (A-15).
3. ADR for mgmt replicas and consistency, consolidating mm F1–F22 (A-02).
4. Seams in `hostd.Host` and `mgmt.Mgmt` (A-16), one component per PR,
   new files only.
5. A nemesis set for the FMEA gaps: control-plane blackhole, ENOSPC on a
   host and on mgmt, and a panic injected into one tenant's registry
   (A-09, A-01).
6. Fleet backup story (A-10) and a mixed-client (stock Tailscale client)
   check in the nightly (A-17).

## 10. Issue drafts

Filed 2026-12-12 as #896–#912 (label `audit-2026-12`; tracking #855), in the order below.


### A-01 Host agent has no panic isolation: one tenant's goroutine takes every tenant (and mgmt) down
- Workstream: architecture
- Impact: high · Kind: failure-mode
- Evidence: no `recover()` in `hostd`, `netd`, `mgmt`, `internal/hostdrun`, `internal/mgmtd` (only `hostd/vm/helper/recover_linux.go:15`, `hostd/vm/helper/uffd_linux.go:106`); netd is a library with one registry per tenant in the hostd process (As built row "§4.1, §4.2"; `docs/footprint.md:17-19`); single mode runs mgmt in the same process (`docs/footprint.md:10-19`, `cmd/tw/up.go:1184`); restart only via the service manager on non-zero exit (`cmd/tw/supervise_exit.go:1-7`); RFC §9 rejoin ≈11 nodes/s per process
- Already known: no (security-model.md "Availability between tenants" covers CPU/memory, not process fate)
- What to change: decide between (a) a `recover()` boundary per tenant registry and per workload goroutine that logs, audits (`host_panic`) and restarts that registry/workload with backoff, keeping the process up; (b) `--separate-host` as the default for installs with more than one tenant, so a host-agent crash never takes mgmt; (c) document shared fate as a known limit and add a panic nemesis so the restart path is proven. (a) and (c) compose.
- Done when: a test injects a panic into one tenant's registry goroutine and the other tenant's node keeps answering (option a), or the limit is in security-model.md and THREAT-MODEL.md §2 with a nemesis proving the service-manager restart (option c); `tw doctor` warns when `tw up` runs without `--service` and more than one tenant exists
- Suites to run: `make test`, `make e2e-multimgmt`, `make e2e-dataplane`
- Labels: audit-2026-12, bug, needs-decision
- Decision needed: (a) costs a careful audit of which goroutines may recover safely (a half-updated `h.mu` state after a panic is worse than a crash) and recommends recovering only at goroutine roots that own no shared lock; (b) costs a second node and `tag:tw-host` grant per machine; (c) is cheapest but leaves the cross-tenant availability event. Recommendation: (a) at goroutine roots that hold no lock (per-connection handlers, per-object join loops, telemetry, path probes) plus (c); keep the crash for anything under `h.mu`. Meanwhile: nothing changes; the service manager restarts the process.

### A-02 Write the ADR for mgmt replicas and store consistency (consolidate mm-loop F1–F22)
- Workstream: architecture
- Impact: high · Kind: drift
- Evidence: ADR-011 ("stateless controller replicas; no Raft") and ADR-028 (§1–2) are the only design records; the mechanisms that make replicas safe are F-rows in `e2e/multimgmt/LEDGER.md` and comments: replica registry `mgmt/replicas.go:14-26`, `:47-70`; store clock `mgmt/storeclock.go:32-110`; audit outbox `mgmt/auditoutbox.go:11`, `mgmt/sqlstore.go:711-766`; durable device deletes (F10/F21); shared throttle (F7); host status in store (F13); mint claims (F3); per-pool and per-run leases `mgmt/warmkeys.go:34`, `mgmt/upgrades.go:7-13`
- Already known: no
- What to change: draft `docs/design/adr/mgmt-replicas.md` (`ADR-mgmt-replicas` until merge, AGENTS.md rule 5) stating the model (shared store as the only coordination; store clock; conditional writes; intents in the change's transaction; one-replica leases for background work), the invariants I3–I9 as the ADR's invariants with their tests, what is deliberately not provided (no leader, no gossip, skew reported not gated), and the amendments to ADR-011/028. Link from the F-rows.
- Done when: the ADR is in `docs/design/adr/README.md`, `TestADRIndex` passes, and `e2e/multimgmt/LOOP.md` points at it
- Suites to run: `make lint-docs test-docs` (docs-only branch)
- Labels: audit-2026-12, documentation, agent-ready

### A-03 Heartbeat fan-in: N+1 lease lookups per host per second; measure, batch, and publish hosts-per-mgmt
- Workstream: architecture
- Impact: high · Kind: scalability
- Evidence: heartbeat and assignment poll every 1 s (`hostd/timing_defaults.go:10`, `hostd/host.go:62`); per heartbeat `TouchHost`, `SetDeploymentStatus` ×D, `RenewLease` ×L, `GetLease` ×C (`mgmt/service.go:657-721`, `mgmt/containers.go:223`), `Revocations`, purges (`:709-716`); then `Assignments` = `latestDeployments` (correlated `NOT EXISTS`, `mgmt/sqlstore.go:1163-1165`) + `GetLease` per deployment (`:1197`); only index `deployments_tw (tenant_id, workload, created_at)` (`:376`); host tick context 10 s (`hostd/host.go:725`); fence after 30 s of failed heartbeats (`:739-747`); no limits.md row for hosts or deployments per mgmt
- Already known: no (#114 covers nodes, not heartbeats)
- What to change: (1) a benchmark that drives N fake hosts × D deployments through `Server.TailnetHandler` on SQLite and Postgres and reports statements and p99 heartbeat latency; (2) `Assignments` as one `JOIN leases` query; (3) a per-host assignments version (max deployment `created_at`, max lease epoch) returned in the heartbeat so an unchanged host skips `Assignments`; (4) a limits.md section "Control plane" with the measured hosts and deployments per mgmt for SQLite and Postgres and the statements per heartbeat
- Done when: statements per heartbeat are O(1) for an unchanged host and ≤ 3 + D for a changed one, the benchmark runs under `make bench`, and limits.md cites it (`TestLimitsDocCitations` passes)
- Suites to run: `make test`, `make test-pg`, `make e2e-multimgmt`, `make e2e-placement`
- Labels: audit-2026-12, enhancement, agent-ready

### A-04 Reaper scans every live object on every replica every 10 s with no status index; lease it to one replica
- Workstream: architecture
- Impact: medium · Kind: scalability
- Evidence: `mgmt/service.go:198-199` (10 s), `:285-307` (every replica's loop), `:2995-3030` (`ListObjects(Status: LiveStatuses)` then `GetObject` per parented object); indexes `mgmt/sqlstore.go:387-388`, `:529-530` (none leads with `status`); kills deduplicated by conditional kill (mm H09, F15)
- Already known: no
- What to change: take a store lease `reaper` (as `warmkeys.go:34` and `upgrades.go:7-13` do) so one replica reaps; add an index `(status, created_at)` (or a partial index on live statuses on Postgres) via a new migration; page the scan by `created_at`; join parents in one query instead of `GetObject` per child
- Done when: `TestMM_Soak` and `TestMM_S10_KillStorm` pass; a test shows one reaper pass per interval across three replicas; `EXPLAIN` on Postgres uses the new index (asserted in `mgmt/sqlstore_pg_test.go` or `make test-pg`)
- Suites to run: `make test`, `make test-pg`, `make e2e-multimgmt`
- Labels: audit-2026-12, enhancement, agent-ready

### A-05 Timing constants that must stay ordered live in five files; put the relations in one place with one test
- Workstream: architecture
- Impact: medium · Kind: invariant-gap
- Evidence: `hostd/host.go:410-416` (FenceAfter 30 s, Max 40 s "below mgmt's 45 s … 5 s margin" by comment), `mgmt/types.go:47-48` (NamespaceLeaseTTL 45 s, HostLeaseTTL 10 s), `hostd/timing_defaults.go:10` (heartbeat 1 s), `mgmt/replicas.go:26` (ReplicaLiveTTL 30 s, "keep ReapInterval well below" by comment) vs `mgmt/service.go:198-199` (ReapInterval 10 s), `mgmt/storeclock.go:48`, `:118-119` (sync 5 s, MaxClockSyncAge 30 s, MaxClockOffset 2 s), `mgmt/dofailover.go:42` (5 s), `mgmt/warmkeys.go:38-50`; only `TestFenceBelowLease` asserts one relation
- Already known: partially (ADR-028 §3–4 states the fence/lease relation)
- What to change: one table in ADR-028 (or the A-02 ADR) listing each constant and the inequality it must satisfy; one test (`mgmt/timing_test.go`, importing hostd's constants as `TestFenceBelowLease` does) asserting every inequality: FenceAfter + margin < NamespaceLeaseTTL; MaxFenceAfter < NamespaceLeaseTTL; k×Heartbeat ≤ HostLeaseTTL; 2×ReapInterval < ReplicaLiveTTL; dbClockSyncEvery < MaxClockSyncAge; WarmKeyTakeMargin > credential-release time
- Done when: the test exists and fails when any constant is changed alone
- Suites to run: `make test`
- Labels: audit-2026-12, enhancement, agent-ready

### A-06 Platform SLIs: mgmt exports two mint histograms and nothing about leases, hosts, store or chain
- Workstream: architecture
- Impact: medium · Kind: operability
- Evidence: `mgmt/metrics.go:26-33` (`tw.mint.duration`, `tw.mint.stage.duration` only); host registry counters are tenant-facing (`tw.invocations`, `tw.do.wakeups`, `tw.public.rejected`, `tw.logs.dropped`, `tw.telemetry.export.*`); `/v1/status` is poll-only (`mgmt/service_v1.go` `Status()`); invariants in §2 have no metric
- Already known: partially (ADR-045 phase 1 is tenant telemetry; phases 2–3 not built)
- What to change: mgmt gauges/counters: hosts live/registered, heartbeats/s and p99 latency, lease renew failures, store statement latency and errors by op, audit outbox depth and drain failures, reaper kills by reason, pending device deletes, clock offset ms, replicas live, `version_skew` refusals; hostd: heartbeat age seconds, fenced (0/1), workloads by status (active/starting/crashloop/failed), nodes ready/pending, restarts total, audit records pending. All under `tw.platform.*`, documented in observability.md
- Done when: `make e2e-observability` scrapes both and asserts the names; a fenced host shows `tw.platform.host.fenced 1` in a hostd test
- Suites to run: `make test`, `make e2e-observability`
- Labels: audit-2026-12, enhancement, agent-ready

### A-07 Reaper has no blast-radius guard: a wrong reap reason kills every tenant's objects in one pass
- Workstream: architecture
- Impact: medium · Kind: failure-mode
- Evidence: `mgmt/service.go:2995-3030` kills with `Cascade: true` for every object whose `ttl_expired`, `parent_dead` or `poolReapReason` says so, with no cap and no sanity check; `By: "tw-reaper"`; devices are deleted durably (mm F10)
- Already known: no
- What to change: cap kills per pass (`Config.ReapMaxKills`, default e.g. 100) and refuse a pass that would kill more than a fraction of live objects (default 20 %) unless `-reaper-unsafe-allow-mass-kill`, logging the refusal at Error with the counts and the first ten object IDs; audit a `reaper_paused` record; surface in `/v1/status`
- Done when: a test seeds 1000 live objects with a bug-like reason and shows the pass refuses and logs; normal TTL expiry of a few objects still works; `TestMM_S10_KillStorm` passes
- Suites to run: `make test`, `make e2e-multimgmt`
- Labels: audit-2026-12, enhancement, agent-ready

### A-08 Platform events (host fenced, chain broken, clock skew, crash loop, version skew) have no push path
- Workstream: architecture
- Impact: medium · Kind: operability
- Evidence: notification webhooks carry `approval_requested` only (ADR-047, `mgmt/notify.go`); fenced hosts, `BrokenAt`, `clock.ok=false`, `crashloop` and `versions.skewed` are visible only in `/v1/status`, `tw ls`, `tw audit` and logs (§8.1)
- Already known: no
- What to change: decide between (a) widening ADR-047's webhooks to a `platform.*` event family sent by mgmt (one place, already has retries and audit); (b) relying on Prometheus alerting over A-06's metrics and documenting example alert rules; (c) both
- Done when: the decision is recorded in ADR-047 (amendment) or a new ADR; for (a) `make e2e-observability` delivers a `platform.host_fenced` webhook in a test; for (b) `docs/observability.md` ships the alert rules and a test keeps them parsing
- Suites to run: `make test`, `make e2e-observability`
- Labels: audit-2026-12, enhancement, needs-decision
- Decision needed: (a) is more code in mgmt and a new tenant-visible contract; (b) assumes operators run Prometheus. Recommendation: (b) first (it falls out of A-06), (a) later for the few events a tenant should see (their workload crash-looping). Meanwhile: poll-only.

### A-09 FMEA gaps have no fault injection: control-plane blackhole, ENOSPC on host and mgmt, panic in one tenant's registry
- Workstream: architecture
- Impact: medium · Kind: failure-mode
- Evidence: `e2e/dataplane/nemesis_test.go` has `moveTo`, `takeover`, `between`; `e2e/multimgmt` covers Postgres and replica faults; nothing injects control loss on a running host (§3 row 6), disk full (`hostd/restart.go:177` is the only ENOSPC-adjacent code; rows 8–9), or a panic (row 20)
- Already known: no
- What to change: three nemeses in `e2e/dataplane`: (1) blackhole the control URL for one host for 60 s and assert existing flows continue and creates return `bootstrap_failed` then recover; (2) fill the host `DataDir` (and separately mgmt's store dir) with a sparse-file-backed tiny filesystem or a quota, assert typed errors, no corruption, recovery after space returns; (3) a test-only hook that panics in one tenant's registry goroutine (behind a build tag), recording what happens today (feeds A-01)
- Done when: each nemesis has a ledger entry in `e2e/dataplane/ledger/` with the observed behaviour, and bugs found are filed with `dataplane-chaos`
- Suites to run: `make e2e-dataplane`
- Labels: audit-2026-12, enhancement, agent-ready

### A-10 A fleet has no backup story: `tw backup` covers this machine only
- Workstream: architecture
- Impact: medium · Kind: data
- Evidence: INSTALL.md "Back up a running install": excludes microVM volumes, Node data dirs and "Other hosts"; no mgmt-driven backup run despite upgrade runs having the machinery (`mgmt/upgrades.go:7-13`); DO replication to a bucket (ADR-056) covers DO storage only when an operator brings a bucket
- Already known: partially (#834 is lifecycle, not backup; ADR-012 "async backup not built", #38)
- What to change: decide between (a) a mgmt-driven backup run (`tw backup fleet`) that asks each host to produce its `hostd/` backup into an operator path or bucket, with `backup.json` per host and a fleet manifest; (b) documenting per-host `tw backup` plus a bucket as the fleet answer and listing what is then still unbacked (microVM volumes); (c) ADR-012's async encrypted DO backup
- Done when: the decision is an ADR amendment (012 or 056); for (a) `e2e/placement` or `e2e/twupgrade` runs a fleet backup and restores a host from it
- Suites to run: `make test`, `make e2e-placement`
- Labels: audit-2026-12, enhancement, needs-decision
- Decision needed: (a) is the operator's expectation and reuses upgrade runs; (b) is cheap and honest; (c) is the RFC's design and the most work. Recommendation: (b) now, (a) when a second multi-host operator exists. Meanwhile: INSTALL.md says what it covers.

### A-11 `Store` capabilities are discovered by 21 runtime type assertions; nothing checks `*SQLStore` satisfies them
- Workstream: architecture
- Impact: medium · Kind: complexity
- Evidence: `grep -o 'm\.store\.([A-Za-z]*)' mgmt/*.go` → 21 distinct optional interfaces (`upgradeStore` ×8 sites, `warmKeyStore` ×5, `workloadForgetStore`, `tenantPurgeStore`, `poolStore`, `StoreClock`, `auditPruner`, `queueStore`, `publicNameStore`, `storeJournal`, …); `Store` itself has 68 methods; a fake or renamed method silently drops the feature (the assertion fails and the code path returns "not supported")
- Already known: no
- What to change: step 1, a `var _ upgradeStore = (*SQLStore)(nil)` block for every optional interface in `mgmt/store_assert.go` (new file); step 2, a test that walks `Mgmt`'s store with reflection and fails on any optional interface the configured store doesn't implement, logged at start; step 3, fold the stable ones into `Store`
- Done when: step 1–2 merged; a renamed store method fails compilation or `TestStoreImplementsAll`
- Suites to run: `make test`
- Labels: audit-2026-12, enhancement, agent-ready

### A-12 SQLite store: no integrity check on open or in `tw doctor`
- Workstream: architecture
- Impact: low · Kind: failure-mode
- Evidence: `mgmt/sqlstore.go:60-66` opens with pragmas only; `cmd/tw/doctor_storage.go:64` checks free space, not the database; a corrupt `mgmt.db` surfaces as query errors at the first write
- Already known: no
- What to change: `PRAGMA quick_check` on open (refuse to start with a clear `store_corrupt` error pointing at `tw backup`/restore) and a `tw doctor store` row that runs it read-only; Postgres: a connectivity + `clock_timestamp()` probe in the same row
- Done when: a test corrupts a copy of `mgmt.db` and sees `store_corrupt`; `errors.md` has the code
- Suites to run: `make test`
- Labels: audit-2026-12, enhancement, agent-ready

### A-13 ADR statuses stale: 004, 005, 007, 018, 060, 041 (store copy), and the As built header
- Workstream: architecture
- Impact: low · Kind: drift
- Evidence: §4.1 table; `docs/design/adr/060-platform-stores-off-mgmt.md:6` "Not built yet" vs `mgmt/migrations/202612110300_store_retire.sql`, `202612110800_store_rejournal.sql` and INSTALL.md "What is durable where"; ADR-041 `:381` lists store copy as not built vs `mgmt/storecopy.go:34-49`; ADR-004/018 Proposed since 2026-11-07; RFC As built header "(v0.2.0)" at 0.7.0
- Already known: no
- What to change: one docs PR: status lines per §4.1; add an "As built" note to ADR-005 naming netd-as-library and shared fate (cross-link A-01); retitle the RFC table "As built (master, 2026-12)"; move RFC §13 to issues or a "Known unknowns" list
- Done when: `make lint-docs test-docs` passes; `TestADRIndex` passes
- Suites to run: `make lint-docs test-docs`
- Labels: audit-2026-12, documentation, agent-ready

### A-14 Document the database RTO the fence assumes (< 30 s) and the stateful downtime of a slow mgmt upgrade
- Workstream: architecture
- Impact: low · Kind: operability
- Evidence: `hostd/host.go:410-416` (fence 30 s, max 40 s), `mgmt/types.go:47` (45 s); postgres.md and upgrading.md do not state that a database failover or a mgmt restart longer than 30 s stops every stateful workload without `"fence": "never"`
- Already known: partially (ADR-028 §3 says so for mgmt; `docs/hosts.md:116-128` mentions `"fence": "never"`)
- What to change: a "What the fence assumes" paragraph in postgres.md (managed-database failover under 30 s; what to expect otherwise) and in upgrading.md (expected stateful pause if the mgmt restart exceeds 30 s; `tw upgrade` prints a one-line warning when stateful workloads exist)
- Done when: docs merged; `tw upgrade` test asserts the warning text
- Suites to run: `make lint-docs test-docs`; `make test` if the CLI warning is added
- Labels: audit-2026-12, documentation, agent-ready

### A-15 Operator runbook indexed by symptom
- Workstream: architecture
- Impact: low · Kind: operability
- Evidence: `docs/troubleshooting.md` headings are developer-first; fixes for "host fenced", "deploy lease_held" (`mgmt/service.go:1262`), "store_degraded" (`mgmt/storedegraded.go:1-14`), "chain BrokenAt", "replica refuses to start" (`mgmt/replicas.go:47-70`), "version_skew", "clock skew" (`mgmt/storeclock.go:133-156`) exist across hosts.md, postgres.md, upgrading.md, errors.md and the mm LEDGER
- Already known: no
- What to change: `docs/operations.md`: one section per symptom with how to confirm (`tw status --json` field, `/v1/status` key, log line), cause, fix, and the invariant it relates to (§2)
- Done when: linked from README/docs index; `make lint-docs test-docs` passes
- Suites to run: `make lint-docs test-docs`
- Labels: audit-2026-12, documentation, agent-ready

### A-16 Seams for the god objects: move heartbeat, reaper and purge state into their own files and components
- Workstream: architecture
- Impact: medium · Kind: complexity
- Evidence: `mgmt.Mgmt` 337 methods across 142 files, `mgmt/service.go` 3487 lines; `hostd.Host` 249 methods, ~50 fields, 159 `h.mu.Lock()` sites; AGENTS.md rule 4 lists `host.go`, `service.go`, `workload.go`, `http.go` as the merge hotspots
- Already known: partially (AGENTS.md rule 4 asks for new files; no refactor planned)
- What to change: pure moves, one per PR, new files only: `mgmt/heartbeat.go` (`ReportHostStatus`, `resolveLease`, `HostReport*`; `mgmt/service.go:657-740`), `mgmt/reaper.go` (the tick body `:285-307` and `Reap` `:2995-3030`), `hostd/heartbeat.go` (`loop`, `tick`, `heartbeat`, `heartbeatRequest`; `hostd/host.go:707-800`), `hostd/purge.go` (a `purger` struct owning `tenantPurge`, `workloadPurge`, `statusUnassigned` with its own mutex; fields at `hostd/host.go:400-408`). Then decide whether `Host`'s object map and workload map get their own locks.
- Done when: each PR is a move with no behaviour change (`make test` green, `git diff --stat` shows the shared file shrinking); the `h.mu` site count drops below 120 after the purge extraction
- Suites to run: `make test`, `make e2e-multimgmt`, `make e2e-placement`
- Labels: audit-2026-12, enhancement, needs-decision
- Decision needed: refactors of the hottest files collide with every open branch; sequence them in a quiet window (after the current security waves land) or not at all. Recommendation: do the four moves in one week when no other PR touches those files; skip the lock split until a profile shows contention. Meanwhile: rule 4 (new code in new files) keeps the files from growing.

### A-17 Mixed-client check in CI: stock Tailscale clients against tailworks nodes (the #738 class)
- Workstream: architecture
- Impact: medium · Kind: failure-mode
- Evidence: `go.mod` pins `tailscale.com v1.107.0-pre` (main) with the un-pin plan in its comment; #738 (stock clients can't handshake on Headscale; "nothing in CI caught it"); netd string-matches health warnable args (`netd/rejoin.go:27-28`, `netd/rejected.go:119`) and sets a process-global envknob (`netd/registry.go:1058`); nightly `e2e-headscale` runs tailworks against Headscale only
- Already known: partially (#738 is the bug; this is the missing gate)
- What to change: in `e2e/headscale`, add one stock `tailscaled` (the release matching the pinned minor, as the demo client does) in a container that joins the same Headscale and fetches a tailworks workload node, and the reverse; fail on handshake timeout. Add a unit test that pins the health warnable code and arg strings netd depends on, so a tailscale bump fails loudly there
- Done when: the nightly suite includes the stock-client step and a deliberate break (an old client) fails it
- Suites to run: `make e2e-headscale`
- Labels: audit-2026-12, enhancement, agent-ready

---

Counts: 17 drafts. By label: `agent-ready` 13 (A-02, A-03, A-04, A-05,
A-06, A-07, A-09, A-11, A-12, A-13, A-14, A-15, A-17), `needs-decision` 4
(A-01, A-08, A-10, A-16); `enhancement` 12, `documentation` 4, `bug` 1.
By impact: high 3 (A-01, A-02, A-03), medium 10 (A-04 to A-11, A-16, A-17),
low 4 (A-12 to A-15).
