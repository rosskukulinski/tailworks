Last update: 2026-12-13 PT. Prometheus alert rules for the platform events (issue #903, audit architecture-08), option (b). PR opened after merging origin/master 7069d53e (no overlapping files; build and the affected tests rerun on the merged tree).

# arch-platform-alerts-903

Issue #903: a fenced host, a broken audit chain, clock skew, a crash loop
and version skew were poll-only (`/v1/status`, `tw ls`, `tw audit`,
logs). The maintainer's decision (2026-12-13) was option (b) first:
Prometheus alert rules over the `tw.platform.*` SLIs of #996, shipped as
an example rules file and documented in `docs/observability.md`; a
tenant-visible push path is a later issue and is not built here.

## What was there

The otel-lgtm stack branch had already landed `deploy/observability/alerts.yaml`
with nine rules and a test that checked their metric names against the
docs table. Two of the five events had no rule and one of them no metric:

- **audit chain broken** (`BrokenAt`): no metric, no rule. `VerifyChain`
  ran only on request (`tw audit`, `GET /v1/audit/verification`, the
  console) and on every `POST /v1/audit` from a host.
- **version skew**: no rule; `versions.skewed` (registered hosts outside
  the window) had no metric, and `tw_platform_api_errors_total{tw_error_code="version_skew"}`
  only counts refused registrations.
- **crash loop**: the rule `increase(tw_platform_host_restarts_total[10m]) > 3`
  stops firing once the restart backoff reaches its cap (`restartCap`,
  5 min: two restarts per 10 min), so a long crash loop went quiet after
  about 15 min.
- `TailworksHostStale` summed `tw_platform_hosts{tw_host_status="stale"}`
  over replicas, so two mgmt replicas doubled the count.
- The shared `refs()` helper in the drift test treated `metric == 1` as a
  label matcher (its regex matched the first `=` of `==`), so the three
  `== 0`/`== 1` rules were checked against nothing.

## Built

- `mgmt/metrics_sli_events.go` (new): two gauges on the SLI registry, in
  `metrics_sli.go`'s style.
  - `tw.platform.audit.chain_ok{tw.audit.chain}` → `tw_platform_audit_chain_ok`:
    `1`/`0` from the last `Mgmt.VerifyChain` of each chain on this
    replica, absent until verified. One line at the emitting site
    (`mgmt/service.go` `VerifyChain`), so every caller feeds it: host
    chains at every `POST /v1/audit`, the mgmt chain on request.
  - `tw.platform.hosts.skewed` → `tw_platform_hosts_skewed`: registered
    hosts outside the version window, read from the hosts table at the
    scrape with `hostSkew` (what `GET /v1/status` puts in
    `versions.skewed`); same 2 s scrape timeout as `tw_platform_hosts`.
- `deploy/observability/alerts.yaml`: twelve rules; each carries a
  comment naming the constant its threshold follows. New:
  `TailworksVersionSkew`, `TailworksAuditChainBroken`, `TailworksRestarts`.
  Changed: `TailworksCrashLoop` reads
  `max_over_time(tw_workloads{tw_workload_status="crashloop"}[5m]) > 0`
  (hostd's own verdict, held for `restartCap`); `TailworksHostStale` uses
  `max`; `TailworksAuditBacklog`'s host threshold is one `auditFlushBatch`
  (1000) instead of 100; `for:` durations re-derived (below).
- `deploy/observability/alerts_test.go` (new, replaces
  `TestAlertsUseDocumentedMetrics`): parses the file as YAML
  (`gopkg.in/yaml.v3`, already in the module graph through oapi-codegen;
  now a direct requirement), and for every rule checks: it is an alert
  with an expression, a severity in {critical, warning, info}, a summary,
  a `for:` Prometheus accepts, balanced brackets and quotes; every metric
  the expression reads is exported by the mgmt registry (`mgmt.Metrics()`)
  or a prepared `hostd.Host`'s registry (walked with `Snapshot` +
  `obs.PromName`, the way `GET /metrics` names them) and documented in
  `docs/observability.md`; and the docs' "Alert rules" table has exactly
  one row per rule. `refs()` fixed to require a quoted value after a
  matcher operator.
- `docs/observability.md`: two metric rows; a "### Alert rules" section
  with one row per alert (means, expression, threshold and why, what to
  do) and a note that these are operator alerts (the tenant path is
  later); the Crash loops section names the two metrics and rules.
- `deploy/observability/README.md`: the Alerts paragraph lists the new
  events and points at the table.
- `e2e/observability`: the hermetic suite now calls
  `GET /v1/audit/verification` (the mgmt chain is verified on request)
  and asserts `tw_platform_hosts_skewed 0` and
  `tw_platform_audit_chain_ok{tw_audit_chain="mgmt"} 1` on mgmt's
  `/metrics`. (A first version also asserted the `host:h1` chain; the
  host chains nothing in that scenario, so the verification lists only
  `mgmt`. The host-chain verdict is covered by the mgmt unit test, which
  verifies a tampered host chain through the same `Mgmt.VerifyChain`.)
- `changes/arch-platform-alerts-903.md` (`kind: feature`, `upgrade: []`).

## Thresholds, by constant

| Rule | Threshold | From |
|---|---|---|
| TargetDown | `for: 2m` | four scrapes at the stack's 30 s `scrape_interval` |
| HostStale | `for: 1m` | stale after `HostLeaseTTL` (10 s, ≥ 3 × `DefaultHeartbeat`); 1 m > `NamespaceLeaseTTL` (45 s): leases expired, workloads fenced since `DefaultFenceAfter` (30 s), movable |
| HostFenced | `for: 1m` | fence at `DefaultFenceAfter` (30 s); 1 m > `NamespaceLeaseTTL` |
| VersionSkew | none; counter window 10 m | a release-line rule (ADR-041 §7), no transient in an orderly upgrade |
| ClockSkew | `for: 1m` | 2 × `MaxClockSyncAge` (30 s); the gauge itself encodes `MaxClockOffset` (2 s), sampled every `dbClockSyncEvery` (5 s) |
| ReplicasDisagree | `for: 5m` | 10 × `ReplicaLiveTTL` (30 s), outlasts a roll |
| LeaseRenewFailures | `> 0` over 5 m | the event is instantaneous; a lease is lost at `NamespaceLeaseTTL` |
| AuditChainBroken | `== 0` | a verdict, no threshold |
| AuditBacklog | outbox `> 0` or host pending `> 1000`, `for: 10m` | outbox sampled every `DefaultReapInterval` (10 s) past the 3 s drain delay; host: one `auditFlushBatch` (1000), spill at `maxPendingAudit` (10 000) |
| CrashLoop | status gauge over `[5m]` | `restartResetAfter` (30 s) defines the status; `restartCap` (5 min) is the longest gap between restarts |
| Restarts | `> 3` over 1 h | `startupRestarts` (3); at `restartCap` a loop restarts 12×/h |
| TelemetryDropped | `> 0` over 10 m | queue 4096 per signal and workload, `ExportEvery` 2 s, metrics every 30 s |

## Tests run (2026-12-13, mini, Go 1.27.5, after `make deps` in a fresh worktree)

`make lint test-docs`: pass.

```
check-secrets-test: ok (11 fixtures)
check-secrets: ok
go test -count=1 . ./docs/... ./agent/... ./internal/catalog/... ./internal/compatdoc/...
ok  	github.com/rosskukulinski/tailworks/docs	0.375s
ok  	github.com/rosskukulinski/tailworks/agent	0.155s
ok  	github.com/rosskukulinski/tailworks/internal/catalog	0.136s
ok  	github.com/rosskukulinski/tailworks/internal/compatdoc	2.497s
go test -count=1 -run 'CLIReference|DesignDocs|DocsNameRealCommands|DocRefCheck|DocPolicySnippets|Skill' ./cmd/tw/
ok  	github.com/rosskukulinski/tailworks/cmd/tw	0.568s
exit=0
```

`go test -race -count=1 -timeout 20m ./mgmt/ ./hostd/ ./deploy/...`, one
run, concurrent with `make lint test-docs` and `make e2e-observability`
on the same machine: two timing failures, both in code this branch
doesn't touch.

```
--- FAIL: TestWorkloadNodeStableName (21.49s)
    workloadname_test.go:88: old entry device not deleted before the redeploy: []
FAIL
FAIL	github.com/rosskukulinski/tailworks/mgmt	340.257s
--- FAIL: TestRealMgmtStores (0.00s)
    --- FAIL: TestRealMgmtStores/Queues (108.57s)
        queues_test.go:247: no delivery of sh1 attempt 1 within 1m0s; log: [...]
        --- FAIL: TestRealMgmtStores/Queues/SlowHeartbeatReleasesBatch (61.94s)
FAIL
FAIL	github.com/rosskukulinski/tailworks/hostd	525.487s
ok  	github.com/rosskukulinski/tailworks/deploy/observability	1.497s
exit=1
```

The first needs the asynchronous device delete to have run before the
next deploy; the second a queue delivery within 1 m, and
`TestRealMgmtStores/Queues` has a history of exactly this under load
(#387, #392, closed as CI-parallelism flakes). Reruns, alone and in
sequence, all pass:

```
go test -race -count=1 -run TestWorkloadNodeStableName ./mgmt/
ok  	github.com/rosskukulinski/tailworks/mgmt	10.902s
go test -race -count=1 -run 'TestRealMgmtStores/Queues' ./hostd/
ok  	github.com/rosskukulinski/tailworks/hostd	47.634s
go test -race -count=1 -timeout 20m ./mgmt/
ok  	github.com/rosskukulinski/tailworks/mgmt	179.924s
```

The new tests, `TestPlatformEventMetrics` (mgmt) and `TestAlertRules`
(deploy/observability), passed in every run. `TestAlertRules` first
failed with `TailworksHostFenced reads no metric: "tw_platform_host_fenced == 1"`
(and the same for `TailworksClockSkew`, `TailworksReplicasDisagree`,
`TailworksAuditChainBroken`), which is how the `refs()` bug surfaced; the
dashboards test still passes with the fixed helper.

`make e2e-observability`: pass (second run; the first failed on the
`host:h1` chain assertion described under Built, which was wrong and is
gone).

```
    observability_test.go:472: OTLP: 4 exports from h1-obsprobe (logs 2, metrics 1, traces 1)
--- PASS: TestObservabilityHermetic (17.96s)
PASS
ok  	github.com/rosskukulinski/tailworks/e2e/observability	18.252s
exit=0
```

## Not run

- `promtool check rules`: `promtool` is not installed here and the
  Prometheus Docker image pull was refused by the session's policy, so no
  tool was installed (as the brief asked). The Go test is the gate; the
  file keeps the shape the previous branch validated with promtool (9
  rules, pass) and only adds rules of the same shape.
- Driving a rule to firing in a live Prometheus: not attempted; the
  bundled stack (`deploy/observability/sandbox.sh`) is the place for that.

## Follow-ups (not in this PR)

- The `mgmt` chain is verified only on request, so
  `tw_platform_audit_chain_ok{tw_audit_chain="mgmt"}` is as fresh as the
  last `tw audit` / `GET /v1/audit/verification` / console visit, and
  absent after a restart until one. A periodic verification inside mgmt
  (under the reaper lease, every hour next to the audit pruner) would make
  it self-updating; the cost is one full chain read per run.
- `tw_platform_lease_renew_failures_total` counts a heartbeat that races a
  move or undeploy (the lease is already released), so
  `TailworksLeaseRenewFailures` can fire once on a routine undeploy. The
  docs say so; separating "lost" from "released" would need the metric to
  tell them apart.
- Option (a), a tenant-visible push path for the few events a tenant
  should see (its workload crash-looping), is the later issue the
  decision names.
