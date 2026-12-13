# FMEA nemeses ledger

Issue #904, from the December 2026 architecture review
(`security/audit-2026-12/architecture.md` §3: the failure-mode table had no
fault injection for rows 6, 8, 9 and 20). Process: `LOOP.md` "FMEA
nemeses". The tests are `TestDataplaneFMEA*` in `nemesis_fmea_test.go`;
each starts its own cluster, injects one fault and asserts the documented
behaviour. Findings are filed as GitHub issues labelled `dataplane-chaos`.

## Status

| Nemesis | FMEA row | Runs | Result |
|---|---|---|---|
| `ControlBlackhole` | 6, host loses Tailscale control | 2 (macOS) | pass, R6-1…R6-4 |
| `HostENOSPC` | 8, disk full on a host | 2 (macOS, HFS+ image) | pass, R8-1…R8-5; finding FM1 (#1029) |
| `MgmtENOSPC` | 9, disk full on mgmt | 2 (macOS, HFS+ image) | pass, R9-1…R9-5 |
| `TenantPanic` | 20, panic in the host agent | 2 (macOS) | pass, R20-1…R20-6 (today's fate, feeds #896) |

All 2026-12-12, macOS (shared machine), `go test -tags e2edataplane -run
TestDataplaneFMEA<name>`. The ENOSPC nemeses need a small filesystem:
macOS mounts a sparse HFS+ image with `hdiutil` (no root); Linux needs a
tmpfs, so they run as root or with passwordless `sudo -n` (the nightly
runners have it) and skip otherwise, naming the platform. Nightly runs all
four with `make e2e-dataplane` (`-run TestDataplane` matches them).

## What each nemesis observed

### Control-plane blackhole (row 6)

`h1`'s nodes reach testcontrol through a TCP proxy; for 60 s it stops
relaying bytes and holds new connections without answering. mgmt, DERP and
the data plane don't go through it.

- Existing flows continued: 220 of 220 Durable Object writes from the
  client node answered during the blackhole, longest gap 1.7 s (R6-1). The
  data plane needs no control connection once the keys are exchanged.
- mgmt saw `h1` live in 31 of 31 polls and `dp` stayed `active/ready`
  (R6-2): a control outage is not a mgmt partition, so nothing fenced
  (ADR-028's fence is about heartbeats to mgmt).
- A create on the blackholed host stalled: a deploy issued 15 s in was
  `assigned/pending` → `active/minted` (key minted by mgmt, node not
  joined) for the remaining 47 s, never `failed` (R6-3). The FMEA row's
  "creates stall" is exact. `bootstrap_failed` is what the create gets after
  netd's `JoinTimeout` (2 min), longer than this blackhole; not exercised.
- Once control was back the stalled node registered at once: `object
  ready` 0.2 s after the heal, `join_ms=46684`, its spans at the Running
  stage only after the heal (R6-4). The new workload answered; `dp` never
  stopped.

### ENOSPC on a host (row 8)

`h1`'s data and run dirs on a 64 MiB filesystem, filled to 0 KiB free for
about 45 s, with `dp` under a write probe (`/reg/incr`, 4/s) and a read
probe (`/reg/get`, 2/s).

- `h1` stayed live at mgmt (18 of 18 polls) and hostd stayed up (R8-1):
  heartbeats need no disk.
- Reads of existing Durable Object state kept working: 28 of 29 (R8-2).
  The one failure was a bare `500` right after a failed write (workerd
  resets the object when a write fails).
- Every DO write failed, 57 of 57, as a bare `500 Internal Server Error`
  (R8-3, recorded: with SQLite's WAL already needing to grow, every put
  hit ENOSPC; a WAL with reusable space would have absorbed some). The
  tenant sees the Worker's uncaught exception, nothing names the disk.
- A deploy onto the full host failed fast and typed, not stalled: 1.2 s
  after the request its status was `failed`, the deployment's error and
  the node's `bootstrap_failed` both naming the cause (`mkdir …: no space
  left on device`) (R8-3).
- A workerd killed with the disk full was restarted 7 times and exited at
  once each time (its log couldn't be written, so the crashloop's log tail
  is empty), backoff 200 ms → 12.8 s exactly as restart.go documents; mgmt
  showed `crashloop`. The 8th attempt landed after space returned and
  served: `dp` wrote again 6.7 s after the heal, and a new deploy onto `h1`
  then succeeded (R8-4).
- The counter never went backwards; 19 acknowledged before the heal, 37
  after (R8-5).
- hostd's own writes under ENOSPC (17 log lines): `child ledger` × 13
  (finding FM1), `recording the DO storage epoch failed`, `deploy failed`,
  `object join failed`, `object node failed`. The audit chain was not
  exercised separately (audit spill is a per-tick flush; its ENOSPC
  behaviour stays untested, FMEA row 8's note).

### ENOSPC on mgmt (row 9)

mgmt's state dir (SQLite, WAL mode) on a 64 MiB filesystem. The nemesis
first runs `PRAGMA wal_checkpoint(TRUNCATE)` (SQLite reuses a WAL's
allocated space after a checkpoint, so a full disk is invisible until the
WAL has to grow), then fills the disk for 38 s: past `FenceAfter` (30 s)
with margin, under the 45 s namespace lease.

- The first write (a deploy) answered `500 internal`, `"database or disk
  is full (13)"`; a read (`GET /v1/deployments/<dp>`) answered normally
  (R9-1). The error is typed `internal`, not `store_unavailable`
  (`isStoreUnavailable` knows Postgres and connection errors, not
  `SQLITE_FULL`; a full disk is not retryable on its own, so `internal` is
  defensible; `Retry-After` would mislead).
- Heartbeats are writes (`TouchHost`): both hosts were `stale` at mgmt
  from t0+9.6 s (`HostLeaseTTL` 10 s) (R9-2).
- `dp` kept answering until t0+29.4 s (86 writes, none failed before the
  fence), then its node was closed by the self-fence (`no successful
  heartbeat; self-fencing stateful workloads` in `h1.log` at 30 s after
  the last successful heartbeat) and the client saw `connection was
  refused`, then timeouts (R9-3). The fence fired inside
  [`FenceAfter` − 3 s, `MaxFenceAfter` + `mgmt.FenceMargin` (5 s)], the
  edge `TestTimingRelations` keeps under the namespace lease; the 0.6 s
  early is the heartbeat period (the last success was before the fill).
- Heal: hosts live 0.5 s after space returned, `dp` redeployed and serving
  3.8 s after, at the same epoch (the lease never expired), a new deploy
  succeeded, `PRAGMA quick_check` of the store `ok`, mgmt never exited
  (R9-4). The counter never went backwards: 105 acknowledged before the
  heal, 121 after (R9-5).

### Panic in one tenant's registry (row 20)

Two tenants on one tailnet (owner tags `tag:tw-t-a`, `tag:tw-t-b`), both
on `h1` (`-insecure-shared-host`); tenant A's `dp` under a write probe
(4/s). The hosts run a `twtestpanic` build whose hook panics at the top of
the registry's join goroutine for the tenant named by
`TW_TEST_PANIC_TENANT`; the fault is tenant B's first create on `h1`. The
harness plays the service manager: restart on a failed exit after the
documented 2 s (`RestartSec=2`, launchd `ThrottleInterval` 2), with the
hook disarmed first.

- Today's fate (A-01, #896): hostd exited with status 2 at once (0.0 s
  after B's create), no recover boundary; `h1.log` ends with `panic:
  twtestpanic: injected panic in tenant tn_…'s registry join goroutine
  (object tiny-…)` (R20-1). Nothing in the process survives: mgmt sees the
  host go stale, and without `--service` nothing restarts it (FMEA row
  20's note).
- The impact crossed tenants: tenant A's node lives in the crashed
  process, so its flows failed from the exit until the restarted hostd
  served again, 5.5 s in total (2 s restart delay + 3.5 s restart): the
  in-flight write hung until the client's timeout, longest gap 5.3 s
  (R20-2). Tenant A's workerd was still alive during the gap, but
  unreachable: the node that fronts it is hostd's.
- The restart converged: `dp` answered 3.5 s after the restart, `active`
  at the same epoch (its lease never expired) (R20-3); the restarted hostd
  killed the orphaned workerd through the child ledger (`killed a child
  process left running by a previous hostd … what="workerd dp"`, #432) and
  none of the old workerds was alive afterwards (R20-4).
- Nothing acknowledged was lost: the counter stayed monotonic, 19 writes
  acknowledged before the crash, 32 at the end (R20-5). Tenant B's
  deployment became `active` once the disarmed hostd re-synced it (R20-6).
- What this nemesis will catch: a recover boundary or per-tenant process
  that changes the fate (R20-1 insists on the exit and names #896), a
  restart that leaves tenant A down past the window, an orphaned workerd,
  or a lost write.

## Findings

| ID | Verdict | Nemesis | Issue | Summary |
|---|---|---|---|---|
| FM1 | OPEN (needs-decision) | `HostENOSPC` | #1029 | hostd's child ledger (`children.json`, #432) is saved as a temp file plus rename, which fails on a full disk (13 `child ledger` warnings in one 20 s window). The on-disk list stays the pre-fault one, so a hostd crash while the disk is full would leave the workerds spawned in the window unreaped. Low impact (needs ENOSPC and a crash in the window); options in the issue |

## Recorded, not gated

- A Durable Object write that fails on ENOSPC reaches the tenant as the
  Worker's bare `500 Internal Server Error` (an uncaught exception in
  `fetch`, Workers semantics). Nothing names the disk; the operator sees
  it in hostd's log and `tw doctor data_disk`.
- A crash-looping workerd's log tail is empty while the disk is full (its
  log can't be written), so `tw ls`'s crashloop error carries no
  diagnostics in exactly the case where it would help.
- `bootstrap_failed` on a create during a control blackhole needs netd's
  2-minute `JoinTimeout` to pass; the 60 s nemesis shows the stall and the
  completion instead.
- The audit spill (`audit-spill.jsonl`) and request logs under ENOSPC were
  not isolated; FMEA row 8's "audit spill and logs behaviour untested"
  stands for the audit chain.

## Harness notes (not product bugs)

- A repeated tw-hostd flag's last value wins (standard `flag`), so the
  nemeses add `-control-url`, `-data-dir`, `-run-dir` and
  `-insecure-shared-host` through `cluster.hostArgs` without touching
  `startHost`. mgmt's state dir is a symlink from `<work>/mgmt` to the
  small filesystem, so `startMgmt` is untouched too.
- The control proxy accepts TCP connections during the blackhole and never
  answers them (no root for a SYN-dropping blackhole); the client sees the
  same silence after the handshake. On the heal it closes every held
  connection so both sides start over at once.
- `wal_checkpoint(TRUNCATE)` before the fill makes "disk full" reach
  SQLite deterministically; without it mgmt kept writing into the WAL's
  reserved space. The same applies to a Durable Object's SQLite inside
  workerd, which the host nemesis can't reach, hence R8-3 records rather
  than gates.
- The panic hook (`netd/testpanic_hook.go`, build tag `twtestpanic`) is
  armed by `TW_TEST_PANIC_TENANT` in the test's environment, which
  `cluster.start` passes to the hosts; the test unsets it before the
  restart, or the re-synced assignment would panic the new hostd again.
- Results dirs: `results/<stamp>-fmea-<name>/` with `report.json` (every
  probe sample), `pids` and the process logs.

## Run log

| Run (results dir) | Nemesis | Verdict |
|---|---|---|
| 20261213T043342Z-fmea-control-blackhole | `ControlBlackhole`, 60 s | pass. 220/220 flows, create stalled 47 s, active 0.2 s after the heal |
| 20261213T043551Z-fmea-host-enospc | `HostENOSPC`, 64 MiB HFS+ | pass. 57/57 writes failed (bare 500), 28/29 reads ok, crashloop ×7, serving 6.7 s after the heal; FM1 |
| 20261213T043755Z-fmea-mgmt-enospc | `MgmtENOSPC`, 38 s | pass. write 500 `internal`, hosts stale at 9.6 s, fence at 29.4 s, live 0.5 s and serving 3.8 s after the heal, quick_check ok |
| 20261213T045048Z-fmea-tenant-panic | `TenantPanic`, 2 s restart delay | pass. exit 2 at 0.0 s, tenant A down 5.5 s, serving 3.5 s after the restart at the same epoch, orphan workerd reaped, 19 → 32 monotonic, B active |
| 20261213T045602Z-fmea-control-blackhole | `ControlBlackhole` (merged tree) | pass. 238/238 flows, create stalled 46 s, active 0.2 s after the heal |
| 20261213T045738Z-fmea-host-enospc | `HostENOSPC` (merged tree) | pass. 58/58 writes failed (bare 500), 29/29 reads ok, crashloop, serving 6.5 s after the heal, 19 → 38 |
| 20261213T045855Z-fmea-mgmt-enospc | `MgmtENOSPC` (merged tree) | pass. hosts stale at 9.9 s, fence at 30.0 s, live 1.0 s and serving 2.5 s after the heal, quick_check ok, 125 → 139 |
| 20261213T050000Z-fmea-tenant-panic | `TenantPanic` (merged tree) | pass. exit 2 at 0.0 s, tenant A down 5.5 s, serving 3.5 s after the restart, orphan reaped, 18 → 30 |
