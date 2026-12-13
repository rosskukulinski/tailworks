Last update: 2026-12-12 19:10 PT. Issues #909 and #910 (December 2026 audit, architecture findings A-14 and A-15): the database RTO and mgmt-restart downtime the host fence assumes, and an operator runbook indexed by symptom.

# arch-operator-docs

Branch `arch-operator-docs`, from `origin/master` at de001b97. Markdown
plus one line in `llms.txt` (`TestLLMsTxt` requires every embedded doc to
be listed there), so `scripts/docs-only.sh` says no and the gates run
were `make lint` and `make test-docs`.

## What changed

- `docs/operations.md` (new): the operator runbook. A table of where the
  signals are (`tw status`, `tw host ls`, `tw ls`, `GET /v1/status`,
  `tw logs --component`, `tw audit`, `tw doctor`), the three deadlines
  (10 s, 30 s, 45 s) that every symptom below comes from, then one section
  per symptom with what it means, how to confirm it, the fix and the rule:
  mgmt down / `unhealthy`; a `stale` host; a host that fenced
  (`heartbeat lost`); `lease_held`, `move_unconfirmed`,
  `takeover_unconfirmed`, `lease_changed`; `crashloop` / `failed`; a
  degraded store; `store_unavailable`; `clock.ok: false` / `clock skew`; a
  replica that refuses to start; `version_skew` and `feature_unavailable`;
  `chain NOT VERIFIED`; a paused or blocked fleet upgrade run; the
  `tw doctor` storage, bucket and workerd-age checks; the restore fence.
- `docs/postgres.md`: "What the fence assumes of the database": the
  heartbeat-is-a-store-write chain, the under-30 s failover assumption,
  what happens within and beyond it, the 40 s ceiling, and the choices
  (`"fence": "never"`, replicas near the database, the restore fence).
- `docs/upgrading.md`: "What stops while mgmt restarts" (a `tw up`
  machine restarts everything; `tw host add` hosts keep stateless
  workloads and fence stateful ones after 30 s; what makes a restart fit;
  replicas rolled one at a time), and one sentence on fleet step 2.
- `docs/errors.md`: `lease_changed`, `move_unconfirmed`,
  `takeover_unconfirmed`. mgmt emits them (`mgmt/service.go`) and the API
  contract lists them, but they had no entry; the runbook links them.
- `docs/troubleshooting.md`, `docs/README.md`, `llms.txt`: links to the
  runbook.

## Where the numbers come from

| Number | Constant or test | File |
|---|---|---|
| heartbeat every 1 s | `DefaultHeartbeat` | `hostd/timing_defaults.go` |
| fence after 30 s; ceiling 40 s | `DefaultFenceAfter`, `MaxFenceAfter` | `hostd/host.go` |
| 40 s + 5 s margin ≤ 45 s | `TestFenceBelowLease` | `hostd/fence_test.go` |
| lease 45 s; host dead to placement after 10 s | `NamespaceLeaseTTL`, `HostLeaseTTL` | `mgmt/types.go` |
| clock offset limit 2 s; sample age limit 30 s; sampled every 5 s | `MaxClockOffset`, `MaxClockSyncAge`, `dbClockSyncEvery` | `mgmt/storeclock.go` |
| a replica counts as live for 30 s | `ReplicaLiveTTL` | `mgmt/replicas.go` |
| Service gate: 3 failed checks, every 2 s | `ServiceGate` defaults | `mgmt/svcgate.go`, `docs/services.md` |
| crash loop backoff 200 ms → 5 min; 3 startup restarts | `restartBase`, `restartCap`, `startupRestarts` | `hostd/restart.go` |
| `store_unavailable`: 10 s journal wait, 2 s read wait | the existing `docs/errors.md` entry | |
| doctor: disk warn 5 GiB / 10 %, fail 1 GiB; quota warn 80 % | `doctorDiskWarn`, `doctorDiskWarnPct`, `doctorDiskFail`, `doctorStoreWarnPct` | `cmd/tw/doctor_storage.go` |
| workerd older than 30 days | `workerdMaxAgeDays` | `cmd/tw/doctor_workerdage.go` |
| measured 32.8 s / 45.3 s | `e2e/locks:TestLocksFailover`, as recorded in `docs/locks.md` | |
| "about a minute until objects rejoin" | the existing statement in `docs/upgrading.md`, Hosts by hand | |
| skew at 0–20 s tested | `TestMM_H10_LeaseClockSkew`, per ADR-028 | |

Log lines and messages are quoted from `hostd/host.go` (`heartbeat
failed`; `no successful heartbeat; self-fencing stateful workloads
(stateless keep serving)`; the audit-head lines), `hostd/stallfence.go`
(the `upstream_unavailable` text), `hostd/workload.go` (`stopped` with
`heartbeat lost`; `deployment active`), `mgmt/service.go` (the
`lease_held` variants, `move_unconfirmed`, `lease_changed`,
`takeover_unconfirmed`), `mgmt/storeclock.go` (`clock skew`, `clock ok`
and both messages), `mgmt/replicas.go` (the `refusing to start` variants,
`replica conflict`), `internal/version/skew.go` and `mgmt/migrations.go`
(the `version_skew` texts), `cmd/tw/ops.go` (`chain NOT VERIFIED`,
`BROKEN at`), `cmd/tw/storedegraded.go` (`✗ store …`), `mgmt/v1.go`
(`live`, `stale`, `pending`).

## Not done, and why

#909 also asks `tw upgrade` to print a one-line warning when stateful
workloads exist, with a test. Not added here. `tw upgrade` lists
deployments through `GET /v1/deployments`, whose items carry `host` and
`namespaces` (the DO classes with nodes) but not mgmt's
`Deployment.Fence`. A guess from `namespaces` misses Workflows,
`"node": false` classes and wrangler-only DO bindings, and warns for
`"fence": "never"` classes, so it would be wrong in both directions. The
right change exposes `fence` on the `Deployment` schema
(`api/openapi.yaml`, `make api`, `DeploymentView` in `mgmt/service.go`),
then adds the warning next to `notActiveWarnings` in
`cmd/tw/upgrade_health.go`, for deployments whose `host` isn't this
machine (on a single `tw up` machine everything restarts with the
process anyway). That is a protocol change and belongs in its own PR.
The hostd fence window has no operator flag either (`FenceAfter` is set
only by tests), so the docs say it is fixed rather than naming one.

## Commands run

- `sh scripts/docs-only.sh` → `docs-only: no; not prose: llms.txt` (exit 1).
  `llms.txt` must list the new doc (`TestLLMsTxt`), so the branch isn't
  docs-only and the full lint ran instead of `lint-docs`.
- `make lint` → exit 0. Tail:
  ```
  check-changes: ok (no upgrade-relevant paths changed)
  …
  go vet -tags e2emultimgmt ./e2e/multimgmt/...
  check-secrets: ok
  ```
- `make test-docs` → exit 0:
  ```
  ok  	github.com/rosskukulinski/tailworks/docs	0.414s
  ok  	github.com/rosskukulinski/tailworks/agent	0.133s
  ok  	github.com/rosskukulinski/tailworks/internal/catalog	0.143s
  ok  	github.com/rosskukulinski/tailworks/internal/compatdoc	2.826s
  go test -count=1 -run 'CLIReference|DesignDocs|DocsNameRealCommands|DocRefCheck|DocPolicySnippets|Skill' ./cmd/tw/
  ok  	github.com/rosskukulinski/tailworks/cmd/tw	0.758s
  ```
- Not run: `make test` (other branches were building on this machine;
  CI runs `make lint test` on the PR because it isn't docs-only). No
  suite in the AGENTS.md table applies: no code, store, template or
  config change.
