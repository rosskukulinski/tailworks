Last update: 2026-12-12 19:20 PT. Platform SLIs on `GET /metrics` (issue #901, audit A-06).

# arch-platform-slis

Issue #901: mgmt exported two mint histograms and nothing about hosts,
leases, the store or the audit chain; hostd nothing about itself. This
branch adds the `tw.platform.*` metrics to both registries, documented in
`docs/observability.md`, with the names shaped for alert rules (#903):
counters `_total`, durations `_seconds`, conditions `0`/`1` gauges.

## Built

- `mgmt/metrics_sli.go` (new): the mgmt set on the existing per-process
  registry (`mgmt/metrics.go`). Counters and histograms are fed from the
  paths they measure; gauges are read at the scrape from the running
  `Mgmt` (`sli.attach` in `Start`), with one small-table read (`hosts`)
  and otherwise in-memory values. Live objects by status are sampled from
  the list the reaper loads every tick anyway, so no scrape scans the
  objects table.
  - `tw.platform.heartbeats{tw.heartbeat.outcome}`,
    `tw.platform.heartbeat.duration` (s),
    `tw.platform.lease.renew_failures` — the `PUT /v1/hosts/{id}/status`
    handler (`mgmt/v1.go`).
  - `tw.platform.store.op.duration{tw.store.op, tw.store.table}` (s),
    `tw.platform.store.errors` — every statement, from the SQL driver.
  - `tw.platform.hosts{tw.host.status}` (live/stale/pending) — `ListHosts`
    at the scrape, 2 s timeout, as `GET /v1/status` reads it.
  - `tw.platform.objects{tw.object.status}` — the reaper's list;
    `tw.platform.reaper.kills{tw.kill.reason}` — its kills (`Reap`).
  - `tw.platform.device_deletes.pending` — `PendingDeletes()`.
  - `tw.platform.audit.outbox`, `tw.platform.audit.appended`,
    `tw.platform.audit.drain_failures` — `mgmt/auditoutbox.go`.
  - `tw.platform.clock.offset` (s), `tw.platform.clock.sync_age` (s),
    `tw.platform.clock.ok` — `clockStatus()`.
  - `tw.platform.replicas.live`, `tw.platform.replicas.ok` —
    `replicaStatus()`.
  - `tw.platform.api.errors{http.response.status_code, tw.error.code}` —
    `writeErr`, so `version_skew` refusals (and every other code in
    `docs/errors.md`) are countable.
- `mgmt/sqlstore_metrics.go` (new): a `database/sql/driver` wrapper
  (`openMetered`, replacing the two `sql.Open` calls in `openSQL`) that
  times every statement and counts failures, labelled by the statement's
  verb and table (parsed from the SQL, parentheses-aware; bounded by the
  schema). It forwards every optional driver interface database/sql probes
  for and answers as database/sql does for a driver without it, so pgx and
  modernc sqlite behave as before.
- `hostd/metrics_sli.go` (new): `tw.platform.host.heartbeat_age` (s),
  `tw.platform.host.fenced`, `tw.platform.host.restarts{…, tw.process}`
  (`restart.go`, `node.go`), `tw.platform.host.audit_pending`. Workloads
  and objects by status were already `tw.workloads` and `tw.do.objects`.
- `internal/mgmtd`: a `-local-dev` mgmt also answers `GET /metrics` on its
  unix socket (behind the host token), as hostd's operator socket does, so
  `tw dev` and the e2e can scrape a mgmt without a tailnet node. Port 9464
  on the tailnet node is unchanged.
- Shared-file edits kept to one call each: `mgmt/service.go` (attach in
  `Start`; sample and count in `Reap`), `mgmt/v1.go`, `mgmt/server.go`,
  `mgmt/sqlstore.go`, `mgmt/auditoutbox.go`, `hostd/telemetry.go` (one
  field, one call), `hostd/restart.go`, `hostd/node.go`,
  `internal/mgmtd/mgmtd.go`.
- Docs: rows for every metric in `docs/observability.md` (hostd and mgmt
  tables) and a note on the `tw.platform.*` naming. Release note:
  `changes/arch-platform-slis.md`.

## Tests

- `go test -count=1 -run 'TestPlatformMetrics|TestStoreOpOf' ./mgmt/`: ok.
  `TestPlatformMetrics` drives a refused and an accepted heartbeat through
  the v1 API and checks the exposition; `TestStoreOpOf` the verb/table
  labels.
- `go test -count=1 -run TestPlatformMetricsFenced ./hostd/`: ok. A host
  whose heartbeats fail past `FenceAfter` fences and shows
  `tw_platform_host_fenced 1` and the heartbeat age; the next answered
  heartbeat clears both.
- `go test -count=1 ./mgmt/...`: ok (`mgmt` 25.9 s, `mgmt/api/v1`,
  `mgmt/ui`).
- `make lint`: ok (after `//lint:ignore SA1019` on the three
  database/sql-style fallbacks in the driver wrapper).
- `make e2e-observability`: PASS (`TestObservabilityHermetic` 36.9 s).
  It now asserts the mgmt names on mgmt's `/metrics` (hosts live 1,
  heartbeats, store ops, replicas 1, clock ok, device deletes 0, audit
  outbox/appended) and the host names on hostd's.
- Not run here: `make test` (CI runs it on the PR), `make test-pg` (the
  driver wrapper is exercised against Postgres by nightly `test-pg`; the
  wrapper forwards pgx's `CheckNamedValue`, `ConnBeginTx`, `ResetSession`
  and `IsValid`).

## Left out, and why

- "Chain length or last-verified age": mgmt has no periodic chain
  verification to report an age from (`VerifyChain` runs on request); the
  outbox depth, appends and drain failures cover the chain's write path.
- hostd "workloads by status" and "nodes ready/pending": already
  `tw.workloads{tw.workload.status}` and `tw.do.objects{tw.object.status}`;
  not duplicated under `tw.platform.*`.
- A per-host heartbeat age on mgmt (hosts × series): `tw.platform.hosts`
  by status is the aggregate; `tw host ls` has the per-host view.
