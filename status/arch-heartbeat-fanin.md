Last update: 2026-12-12 20:47 PT. Heartbeat fan-in batched (issue #898, audit finding A-03): 10 statements per heartbeat whatever the host runs, an assignments version so steady hosts don't list, the host lookup indexed; measured before and after.

# arch-heartbeat-fanin: the heartbeat's N+1 (issue #898)

Audit finding A-03 (`security/audit-2026-12/architecture.md` §7.1): every
host heartbeated once a second and then listed its assignments, and both
grew with what the host ran: one `SetDeploymentStatus` and one
`MarkDeploymentActive` probe per deployment, one `RenewLease` per lease,
then a listing that read the host's latest deployments and one lease,
one tenant, one cron minute and one deployment row per deployment. Plus
`TailnetHandler` read every registered host on every host request to map
the caller's node to a host ID.

## What's built

- `mgmt/sqlstore_assignments.go` (new): `Assignments` as one join
  (deployments ⋈ leases, left-joined to `workload_cron_last`), with the
  per-item semantics of before (a test compares it with the old
  per-deployment lookups on a seeded store); `AssignmentsVersion`, a hash
  of the ordered (deployment, epoch, since) tuples, changing exactly when
  the assignments change; `RenewLeases` and `SetDeploymentStatuses`, one
  statement for a heartbeat's renewals and statuses (`UPDATE … FROM
  (VALUES …)`, which also stamps `active_at` once, as
  `MarkDeploymentActive` did); `HostByNodeID`, one indexed read.
- `mgmt/heartbeat.go` (new): the heartbeat's use of them; `ReportHostStatus`
  (`mgmt/service.go`) calls three helpers and answers `assignmentsVersion`.
- `mgmt/migrations/202612130323_heartbeat_indexes.sql`: `hosts(node_id)`,
  `deployments(host_id, created_at)` (expand only).
- `hostd/assignsync.go` (new): a tick lists the assignments when the
  version changed, when mgmt reports none (an older mgmt: every tick, as
  before), when a push, a revoke or a failed heartbeat asked, and every
  `AssignmentsRefreshTicks` (10) heartbeats as a safety net. `hostd/host.go`:
  one field, one call in `heartbeat`, the `if` around `syncAssignments`,
  one line in `TriggerSync` and in the failed-heartbeat branch.
- `api/openapi.yaml`: `HostStatusResponse.assignmentsVersion`; the
  heartbeat description said "every 3 s" and "TTL 15 s" (it is 1 s and
  45 s). `make api` regenerated the clients and the contract.
- `mgmt/metrics_heartbeat.go` (new): `tw.platform.assignments.lists` and
  `tw.platform.assignments.list.duration` (`docs/observability.md`). The
  hosts gauge and the heartbeat duration histogram landed with #996
  (`tw.platform.hosts`, `tw.platform.heartbeat.duration`), so this branch
  doesn't duplicate them.
- `mgmt/heartbeat_bench_test.go` (new): `BenchmarkHeartbeat`, N hosts × D
  deployments through `Server.TailnetHandler`, statements counted at the
  SQL driver (a test-only `database/sql/driver` wrapper), p99 reported; on
  SQLite and, with `TW_TEST_POSTGRES_DSN`, Postgres. `make bench` runs it.
- `docs/limits.md` "Control plane": the fixed counts and the measurements
  (`TestLimitsDocCitations` resolves the two anchors).
- `Mgmt.Assignments` reads each tenant once per listing and takes the cron
  minute from the join; `ListHostAssignments` no longer re-reads every
  deployment for its page key (`Assignment.CreatedAt`).

## Measured (`go test -run '^$' -bench Heartbeat -benchtime 2s ./mgmt/`, before at be6f5d47, after at this branch; one client, alone on an M-series laptop, Postgres 17 in a container)

| Store | Hosts | Deps/host | Statements per tick before → after (unchanged / changed) | ms per tick before → after | p99 ms before → after |
|---|---|---|---|---|---|
| SQLite | 100 | 1 | 17 → 10 / 14 | 0.76 → 0.20 / 0.29 | 1.6 → 0.36 / 0.55 |
| SQLite | 100 | 10 | 80 → 10 / 14 | 2.4 → 0.40 / 1.3 | 3.6 → 0.68 / 16 |
| SQLite | 100 | 50 | 360 → 10 / 14 | 9.9 → 1.2 / 2.3 | 12 → 2.1 / 3.9 |
| SQLite | 1000 | 10 | 80 → 10 | 10.9 → 1.9 | 22 → 3.7 |
| Postgres | 100 | 1 | 17 → 10 / 14 | 7.0 → 2.1–5.9 / 2.5–7.5 | 14 → 3.6–74 / 4.1–141 |
| Postgres | 100 | 10 | 80 → 10 / 14 | 25 → 4.5–7.1 / 4.7–7.0 | 33 → 12–35 / 14–107 |
| Postgres | 100 | 50 | 360 → 10 / 14 | 165 → 2.8–7.6 / 4.9–7.7 | 368 → 6.1–35 / 9.6–78 |
| Postgres | 1000 | 10 | 80 → 10 | 21 → 3.7–7.9 | 174 → 11–50 |

Postgres ranges are two runs: the container on a laptop varies 2–3× run
to run, so the statement counts are the claim. A "changed" tick is the
heartbeat (10) plus the listing (4: host by node, the join, one tenant
read, and `GetHost`); a cron minute or a DO replication state adds one
statement per such deployment (`AdvanceCronLast`, `SetDOReplication`).

The issue's "done when": statements per heartbeat are O(1) for an
unchanged host (10, whatever D) and 14 for a changed one with one tenant
(the "≤ 3 + D" bound holds from D = 11 up; below it the fixed cost is the
heartbeat's own: host lookup, touch, statuses, renewals, containers,
revocations, three purge lists, version). `make bench` runs the
benchmark; limits.md cites it.

## Tests

All from the worktree, on the branch rebased onto `origin/master` 6d31ce8a.
The final rebase onto e633759f was clean (no shared files); after it:
`make api` (no diff), `go build ./...`, `go vet ./mgmt/ ./hostd/`, gofmt,
the new mgmt and hostd tests and `go test ./docs/` were rerun (all ok).

```
$ go test -count=1 ./mgmt/...
ok  	github.com/rosskukulinski/tailworks/mgmt	27.393s
ok  	github.com/rosskukulinski/tailworks/mgmt/api/v1	0.417s
ok  	github.com/rosskukulinski/tailworks/mgmt/ui	0.418s

$ go test -count=1 ./hostd/
ok  	github.com/rosskukulinski/tailworks/hostd	10.607s

$ make test-pg            # Postgres 17 in Docker (orbstack); both phases
ok  	github.com/rosskukulinski/tailworks/mgmt	83.594s
(the new store tests ran as */postgres subtests: Assignments parity,
AssignmentsVersion, RenewLeases incl. 2*batchRows+7 leases,
SetDeploymentStatuses, HostByNodeID; TestAPIHeartbeatAssignmentsVersion
with TW_TEST_API_POSTGRES=1)

$ go test -run '^$' -bench Heartbeat -benchtime 2s ./mgmt/   # table above
$ go test -count=1 ./docs/                                   # limits citations
ok  	github.com/rosskukulinski/tailworks/docs	0.363s
$ make api                                                   # no diff
$ make changes-check
check-changes: ok (needs: protocol schema-expand or schema-contract; found in changes/arch-heartbeat-fanin.md)
```

```
$ make lint                                                  # on the 6d31ce8a-based tree
go vet -tags e2emultimgmt ./e2e/multimgmt/...
check-secrets-test: ok (11 fixtures)
check-secrets: ok
(exit 0; a first run flagged three SA1019 calls of the pre-Go 1.8 driver
methods in the benchmark's wrapper and the then-unused cronLastFor; both
fixed, see the commit)
```

`make e2e-multimgmt`: the heartbeat path's replica behaviour is unchanged
in kind (renewals stay conditional on `(holder, epoch)` in the store; the
version is derived from the store, so every replica answers the same),
so the suite is not strictly required by this change. It was started
anyway and stopped: another agent's `make e2e-multimgmt` was running on
the same machine, and the harness uses one fixed container name
(`tw-mm-pg`, `TW_MM_PG_NAME`) and store, so the two runs took each
other's Postgres down (`replicas sharing a store must share custody`,
`container name "/tw-mm-pg" is already in use`); every scenario failed at
setup within a second. Not retried, to let the other run go first; a
second run on one machine needs `TW_MM_PG_NAME=<other name>`. The nightly
runs the suite on master.

Not run here: the full `make test` (CI runs it on the PR), `make
e2e-placement` (placement and D1 moves are untouched; the lease move path
`MoveLease` is not changed).

## Findings

- `TailnetHandler` listed every host on every host request (N hosts →
  N² host rows a second). Now one indexed read (`HostByNodeID`), the same
  "newest registration wins" as the scan.
- Not changed, worth a look: a heartbeat whose lease renew fails for any
  reason, a store error included, is told to revoke the lease (the host
  then fences the workload). That was per-lease behaviour before and is
  kept; with one statement for all renewals, a transient store error now
  revokes every lease of the heartbeat at once, as every per-lease
  statement would have failed during the same outage. Answering the
  heartbeat with an error instead (the host retries; it fences after
  30 s) is the safer design; it is a behaviour change outside this issue.
- `assignmentsChanged` in the heartbeat reply was in the spec and the
  types but never set by mgmt; hostd now honours it (a listing).
- The version covers deployments and leases, not tenant settings; those
  reach a steady host within 10 heartbeats instead of 1 (pushes already
  cover deploys, undeploys, moves and `tw expose`).

## Not done

- A fleet-size figure for limits.md: the benchmark is one client in turn;
  a validated hosts-per-replica number needs hosts heartbeating in
  parallel over a network against a Postgres on its own machine, with
  mints and API traffic alongside (limits.md says so).
- `AdvanceCronLast` and `SetDOReplication` stay one statement per
  deployment that reports a cron minute or a DO replication state.
