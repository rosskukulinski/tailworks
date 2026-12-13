# ADR-066: Cron triggers run on the host that serves the active deployment, at most once per minute per host, best effort; a host with a stale heartbeat starts none

**Date:** 2026-12-12
**Status:** Accepted (2026-12-12), recording what shipped in tailworks 0.2.0
and was hardened since (#152, #566, #594, #600). Built: `hostd/cron.go`,
`hostd/cronlast.go`, `internal/cron`, `mgmt/cronlast.go`
(`workload_cron_last`). Results: [cron-triggers.md](../../cron-triggers.md),
`hostd:TestCronTriggers`, `hostd:TestCronLastSurvivesRestart`,
`hostd:TestCronLastFarAheadIgnored`, `make e2e-dataplane-cron`
(`e2e/dataplane/ledger/cron-alarms.md`: 30+ clean seeds per platform with
clock faults). Backfilled from the 2026-12 ADR review (issue #918).

## Context

- Cloudflare's `triggers.crons` runs a Worker's `scheduled()` on a
  schedule, best effort and not exactly once. Projects use it unmodified
  ([COMPAT.md](../../COMPAT.md)), so tailworks needs the same binding and a
  delivery rule that fits hosts which lose mgmt, sleep, or have their
  clocks stepped.
- tailworks has no central scheduler: mgmt holds leases, not timers
  (ADR-011), and the maintainer's principle keeps the control plane off
  tenant paths (#38).
- A stateless workload keeps serving through a partition from mgmt
  (ADR-028 fences stateful namespaces only), so during a partition "the
  host that serves the active deployment" may be two hosts.

## Decision

1. **The host runs them, not mgmt.** hostd fires each active workload's
   crons against the default export's `scheduled()` in UTC at minute
   granularity, over the instance's private ingress as
   `cf.tw {kind: "scheduled"}`, which only hostd can set. Nobody on the
   tailnet can trigger a run, and the platform wrapper checks that the cron
   is one the running deployment declares.
2. **Only the host serving the active deployment, and only while its
   heartbeat to mgmt is fresh** (within `FenceAfter`, 30 s), starts a run.
   That holds for stateless workloads too, so a partition does not run a
   minute twice; at worst it skips minutes.
3. **At most once per minute per (workload, trigger) on a host**, kept in
   the host's data dir across restarts. A clock stepped back does not
   re-run minutes; one stepped forward, or a host that slept, does not
   backfill; a stored minute more than 15 minutes ahead of the clock is
   ignored. The last minute run is reported in the host's heartbeat, kept
   by mgmt per workload (`workload_cron_last`) and handed to the next host
   on a move, so a host whose clock is behind the old host's does not rerun
   it (#600).
4. **No overlap on a host.** A trigger whose previous run, `waitUntil` work
   included, is still going is skipped and logged, not queued. A run is
   bounded by `CronTimeout` (15 minutes) and cancelled at the limit; it
   counts as an in-flight request, so a deploy drains it like any other.
5. **No retries.** Outcomes and failures go to hostd's log, tagged with
   workload, cron and `scheduledTime`.
6. **A cron run has no caller**; its egress leaves from the workload's own
   node under the workload's tailnet policy.

## Alternatives considered

- **mgmt as the scheduler** (a timer table, delivery to the lease holder).
  Closer to exactly-once across hosts, but it puts mgmt on a tenant path
  every minute per trigger and runs nothing during an mgmt outage; rejected
  by the principle above.
- **Cancel every in-flight run when the heartbeat goes stale** (the fix
  #566 did not take). Would make no-overlap hold across a takeover for
  stateless workloads, at the price of every long job dying in any short
  mgmt outage. The overlap window is bounded instead: at most the old run's
  remaining time, up to the 15-minute limit.
- **Fence stateless workloads too** (what ADR-028 §3 moved away from).
  Would stop the overlap and stop every stateless Worker serving through a
  partition.
- **Exactly once through a Durable Object alarm per trigger.** Alarms are
  per object and are lost in facet mode (ADR-019 rule 5); a cron is per
  workload, and the alarm would move the problem, not solve it.

## Consequences and residual risks

- Best effort, as on Cloudflare: skipped minutes under partition or sleep,
  no backfill, at most one run per minute per host.
- **Across a takeover, runs of a stateless workload can overlap** for up to
  the old run's remaining time (#566, documented in
  [cron-triggers.md](../../cron-triggers.md)): no-overlap is per host.
  Stateful workloads are fenced and do not overlap. A stalled host's run
  also stops at its first heartbeat after resuming, which revokes the
  workload.
- Starting a run depends on mgmt being reachable within the last 30 s, by
  design; running one does not.
- Residual: there is no CPU limit, so a synchronous loop in `scheduled()`
  cannot be interrupted at the timeout
  ([limits.md](../../limits.md#limits-that-dont-exist)); a call the run made
  into a Durable Object finishes in that object.
