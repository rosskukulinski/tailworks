Last update: 2026-12-12 21:15 PT. Reaper leased to one replica, status-indexed scan, blast-radius cap (issues #899, #902; audit findings A-04, A-07).

# arch-reaper: one reaper, indexed, with a blast-radius cap

Branch `arch-reaper`. Fixes two architecture-review findings from
`security/audit-2026-12/architecture.md`:

- **A-04 / #899**: the reaper listed every live object on every replica
  every 10 s (`ListObjects(Status: LiveStatuses)`, then a `GetObject` per
  sub-agent to check its parent) with no index leading on `status`.
- **A-07 / #902**: a wrong reap reason (a bug in the TTL math, the parent
  lookup or the pool deadline) would have killed every tenant's objects,
  devices included, in one pass.

## What's built

- `mgmt/reaper.go` (new): the reaper, moved out of `service.go` whole
  (`reaperLoop` is the old tick body; `service.go` keeps one `go
  m.reaperLoop()` in `Start`, one `m.releaseReapLease()` in `Close`, the
  `ReapMaxKills` config field and the `reaper reaperState` field).
  - **Lease**: every replica's tick calls `AcquireLease("reaper",
    replicaID, 3 × ReapInterval, now)` (the store lease that `warmkeys.go`
    and `upgrades.go` already use). The holder renews by taking it again;
    the others get `ErrLeaseHeld` and skip, so one pass runs per interval
    across the fleet. A holder that dies loses the lease after
    `reapLeaseTicks` (3) intervals (30 s by default, 6 s in the multimgmt
    suite); `Close` releases it, so a clean shutdown hands over at once.
    `TestTimingRelations` (`mgmt/timing_test.go`) pins `reapLeaseTicks ≥ 2`
    and `reapLeaseTicks × DefaultReapInterval ≤ ReplicaLiveTTL`; ADR-028's
    timing table has the row. Two replicas reaping at once (a lease lost
    mid-pass) stays safe through the conditional kill (H09).
  - **Guard**: `Config.ReapMaxKills` (`tw-mgmt -reap-max-kills`, default
    `DefaultReapMaxKills` = 100, -1 = no cap). A pass counts candidates per
    reason first (`ReapCounts`) and reaps only the reasons at or under the
    cap. A reason over it is *halted*: nothing is killed for it, the
    refusal is logged at Error (reason, count, cap, the oldest ten object
    IDs, the fix), one `reap_halted` audit record is written per episode
    (`ActingFor: tw-reaper`), and `GET /v1/status` gets a `reaper` object
    (`ok`, `holder`, `maxKills`, `halted[]`, `message`) whose `ok` folds into
    the top-level `ok`. `tw status` prints `✗ reaper halted: …` plus the fix
    (`cmd/tw/status_reaper.go`). Halted reasons are recomputed from the
    store on each status call, so every replica reports the same. The other
    reasons are still reaped while one is halted.
- `mgmt/sqlstore_reaper.go` (new): `ReapCounts` and `ReapCandidates`, the
  classification as one SQL `CASE` (TTL, then a `NOT EXISTS` parent lookup
  by primary key, then the pool deadline) over `objects WHERE status IN
  (live)`, oldest first. `poolReapReason` (`poolreap.go`) is gone; its
  table test became the store-level `TestStoreReapReasons`.
- `mgmt/migrations/202612131700_objects_status_created.sql` (new): index
  `objects_status_created (status, created_at, id)`.
  `TestStoreReapQueriesUseStatusIndex` asserts the plan uses it on SQLite
  (`EXPLAIN QUERY PLAN`) and Postgres (`EXPLAIN` with `SET LOCAL
  enable_seqscan = off`, run by `make test-pg`).
- `tw.platform.objects` (`metrics_sli.go`): fed by `CountObjects` on every
  replica's tick (`sampleLiveObjects`) instead of the holder's object list.
- Spec: `Status.reaper`, `StatusReaper`, `ReapHalt`, audit kind
  `reap_halted` (`api/openapi.yaml`; `make api` regenerated the rest).
  `schema/cli.schema.json` gets `status.reaper`.
- Docs: `docs/limits.md` row (cap), `docs/postgres.md` (who reaps, the
  handover), `docs/observability.md` (the gauge), ADR-028 timing row.
- `changes/arch-reaper.md`: `feature`, upgrade `schema-expand, protocol,
  cli-json`.

## Decisions

- Count cap only, no fraction-of-live rule: a fraction halts small fleets on
  normal expiries (10 objects, 5 expire = 50 %), and the issue's own
  proposal was a count. Documented in `docs/limits.md`; `-1` turns it off.
- A reason over the cap is refused *whole* rather than killing the oldest
  100 and stopping: a wrong reason would otherwise still kill 100 objects
  per pass, 600 a minute.
- The halted set is per replica in memory (for the once-per-episode log and
  audit record) but computed from the store for status, so a status read
  from a non-holder is right too.
- `GET /v1/status` runs `ReapCounts` (one indexed aggregate) per call. It is
  the same shape as `CountObjects`, which the status already runs.

## Tests

All from the worktree, after merging `origin/master` (3ad76f02).

| Command | Result |
| --- | --- |
| `go test -count=1 ./mgmt/... ./cmd/tw ./cmd/tw-mgmt ./internal/mgmtd` | pass (`mgmt` 25.7 s, `cmd/tw` 27.4 s). After the merge `TestStoreCapabilitiesListed` (new on master, #997) wanted `reapStore` in `store_caps.go`: listed; `go test -count=1 ./mgmt/...` passes again (`ok mgmt 24.0 s`) |
| `go test -count=1 ./docs/... ./schema/...` | pass (`TestLimitsDocCitations` resolves `mgmt/reaper.go:DefaultReapMaxKills`) |
| `make test-pg` | pass: store suite `ok mgmt 73.6 s`, API suite on Postgres `ok mgmt 115.4 s`; `TestStoreReapQueriesUseStatusIndex/postgres`, `TestStoreReapReasons/postgres`, `TestReaperKillCapHaltsMassReap`, `TestReaperStatusV1` all ran on Postgres |
| `make e2e-multimgmt` (seed 1) | S1–S9 pass with every invariant ok (I9 drained in ≤ 14 s). S10 onwards never started: another worktree's run grabbed the shared `tw-mm-pg` container mid-suite (`docker run postgres: container is marked for removal` / `name already in use`). Rerun of those 16 scenarios with `TW_MM_PG_NAME=tw-mm-pg-arch-reaper TW_MM_PG_PORT=55444`: all 15 pass (Soak 113 s, S11 50 s, S12 5 s, H01–H24) except S10, which failed I3 once: one `minted` object whose credential could not be released (`custody: not found`); its only log line is `mint failed; retrying … context deadline exceeded`, mints were queued 23 s and the audit outbox hit Postgres lock timeouts, with load average 29 while a second worktree's full suite ran at the same time. The reaper neither mints nor touches custody. S10 alone, retried at load 8: pass, `I3 ok: … 0/670`, `I9 ok: drained in 36s`, `ok e2e/multimgmt 113.539s`. So every scenario has passed on this branch |
| `make lint` | pass (api-check, compat-check, changes-check, gofmt, vet, staticcheck, vulncheck, check-secrets); run before the two-line `store_caps.go` fix, which `gofmt -l` and `go vet ./mgmt` cover |

Not run: `make e2e-locks` (no new lock or lease primitive: the reaper reuses
the store lease), the full `make test` (CI).

## Gaps / follow-ups

- `tw up` has no flag for the cap (`internal/mgmtd.Options.ReapMaxKills` is
  set by `tw-mgmt -reap-max-kills` only); `tw up` machines keep the default.
- A new holder (after a handover) writes its own `reap_halted` record for
  an episode that is still going; one record per holder episode, not per
  episode.
- Between `ReapCounts` and `ReapCandidates` more objects can qualify, so a
  pass can kill a few more than the cap for a reason that sat just under
  it; the guard is about orders of magnitude, not an exact budget.
