Last update: 2026-12-12 20:00 PT. #909 remainder (the `tw upgrade` fence warning, `fence` on the Deployment schema) and #984 (short-digest panic) implemented and tested; PR opened.

# fix-upgrade-fence-warning

Branch `fix-upgrade-fence-warning`, off master at 0dd0ce92 (#1003).
Closes #909 (the scope left in the last maintainer comment: the one-line
`tw upgrade` warning, which needed `fence` on the `Deployment` schema) and
#984.

## What changed

### #909: `tw upgrade` warns when stateful workloads will pause

- `api/openapi.yaml`: `Deployment.fence` (boolean, optional), right after
  `namespaces`. `make api` regenerated `mgmt/api/v1/api.gen.go` and
  `docs/contracts/mgmt-api.md`; `hostd/mgmtapi/v1/client.gen.go` is
  unchanged, since the client is generated only for the operations in
  `include-operation-ids`, none of which returns a Deployment.
  - **Decision: a boolean, not a string enum.** The brief asked for a
    string enum of the existing fence policy values, but there is only one:
    `"fence": "never"` per class in `tailworks.jsonc`. mgmt's
    `Deployment.Fence` is a bool computed from the bundle (`BundleStateful`),
    and the API already models the same bit as `Assignment.fence`
    (boolean). An enum would have had to invent a name for the default.
- `mgmt/service.go`: `DeploymentView.Fence` (its own comment group) and
  `v.Fence = d.Fence` in `GetDeployment`, so `GET /v1/deployments`,
  `GET /v1/deployments/{id}` and the deploy response carry it.
  `mgmt/deployment_fence_test.go` deploys a stateless, a stateful and a
  `"fence": "never"` workload and checks the view (false, true, false) and
  its JSON.
- `cmd/tw/upgrade_fence.go` (new): `fenced()` (fence set and status not
  stopped, superseded or failed), `fenceWarning(snap)` →
  `N stateful workloads pause if mgmt is down longer than 30 s (fence); see docs/upgrading.md`
  (`1 stateful workload pauses …` for one; the 30 comes from
  `hostd.DefaultFenceAfter`, which `cmd/tw` already imports),
  `preUpgradeWarnings(snap)` (the not-active lines, then the fence line, for
  the plan) and `warnFence(jsonMode, snap)` (one stderr line, not in
  `--json`).
- `cmd/tw/upgrade_health.go`: `upgradeDeployment.Fence`. `cmd/tw/upgrade.go`:
  two lines, the plan uses `preUpgradeWarnings`, and `warnFence(*f.json,
  prior)` runs right before `stopTw`.
- How "stateful" is determined: by `fence` itself. The Deployment item
  exposes nothing else that says stateful, and mgmt sets `Fence` exactly
  when the bundle has Durable Objects (or Workflows) in a class not marked
  `"fence": "never"` (ADR-028 §3), which is also what `docs/upgrading.md`
  calls stateful. Deployments that are stopped, superseded or failed are not
  counted: nothing runs that could pause.
- Where it prints: the live run prints the stderr line right before it
  stops tailworks (after the backup, next to the existing `! … the health
  check won't count it` lines; suppressed in `--json`, whose result has it
  under `plan.warnings`). `tw upgrade --plan` and the interactive plan list
  it among the plan's warnings, so an interactive run sees it in the plan
  and again right before the stop, as the not-active warnings already do.
  With tailworks not running (`supervisorAlive` false, nothing to restart)
  there is no warning; with a mgmt from before the field, `fence` decodes
  false and there is no warning either.
- `docs/upgrading.md` ("What stops while mgmt restarts"): a paragraph on
  the warning, wording identical to the CLI's. No help text changed, so no
  `make cli-docs`.
- `changes/fix-upgrade-fence-warning.md`: kind `feature`, upgrade
  `[protocol]` (`make changes-check` asked for it).
- Left out: `tw upgrade rollback` restarts mgmt too and takes the same
  snapshot (`upgrade_rollback.go`) but prints no warning. One `warnFence`
  call would add it; out of the issue's scope, so not done here.

### #984: `tw image public ls` panicked on a digest shorter than 19 bytes

- `cmd/tw/digestfmt.go` (new): `shortDigest(d)` returns the digest whole
  when it is at most 19 runes, else the first 19 and `…` (by runes, so a
  multibyte string is not cut mid-rune). `images.go` prints
  `tsafe(shortDigest(p.Digest))`, through `tsafe` like the other columns.
- `cmd/tw/digestfmt_test.go`: lengths 0, 18, 19 and 71 (plus a 20-rune
  multibyte string); none panics, and the 71-character sha256 digest's
  column equals the old `tsafe(d[:19]+"…")` exactly.

## Commands run

Shared, loaded machine: the full `make test` was not run (CI runs it on
the PR). The suites that need Docker, a tailnet or credentials were not
run; nothing here touches the store, migrations, leases or placement.

```
$ make api && git status --short
 M api/openapi.yaml
 M docs/contracts/mgmt-api.md
 M mgmt/api/v1/api.gen.go
(+ the hand-edited files; hostd/mgmtapi/v1/client.gen.go unchanged)

$ go test -count=1 ./cmd/tw/ ./mgmt/ -run 'Upgrade|Image|Digest|Deployment|Fence' 2>&1 | tail -20
ok  	github.com/rosskukulinski/tailworks/cmd/tw	1.417s
ok  	github.com/rosskukulinski/tailworks/mgmt	2.391s

$ go test -count=1 ./mgmt/api/...
ok  	github.com/rosskukulinski/tailworks/mgmt/api/v1	0.578s

$ go test -count=1 ./cmd/tw/ -run 'TestFenceWarning|TestShortDigest|TestGate|TestNotActive' -v
--- PASS: TestFenceWarningFromMgmt (0.00s)
--- PASS: TestShortDigest (0.00s)
--- PASS: TestNotActiveReporting (0.00s)
--- PASS: TestGateWithoutSnapshotChecksEverything (0.00s)
--- PASS: TestGateIgnoresDeploymentsFailedBefore (0.00s)
--- PASS: TestFenceWarning (0.00s)
ok  	github.com/rosskukulinski/tailworks/cmd/tw	0.426s

$ go test -count=1 ./mgmt/ -run 'TestDeploymentViewFence|TestMM_F9_AssignmentFence' -v
--- PASS: TestMM_F9_AssignmentFence (0.07s)
--- PASS: TestDeploymentViewFence (0.07s)
ok  	github.com/rosskukulinski/tailworks/mgmt	0.427s

$ go test -count=1 ./cmd/tw/ -run 'TestDocsNameRealCommands|TestCLIReferenceUpToDate' -v
--- PASS: TestCLIReferenceUpToDate (0.01s)
--- PASS: TestDocsNameRealCommands (0.02s)
ok  	github.com/rosskukulinski/tailworks/cmd/tw	0.381s

$ go test -count=1 ./cmd/tw/ -run 'TestDocs|TestCLIReferenceUpToDate|TestCLIJSON|TestErrorsCatalog'
ok  	github.com/rosskukulinski/tailworks/cmd/tw	13.847s

$ sh scripts/check-changes.sh
check-changes: ok (needs: protocol; found in changes/fix-upgrade-fence-warning.md)

$ sh scripts/check-secrets.sh
check-secrets: ok

$ make lint   (first run, before committing: api-check compares the
               generated files with the index, so it failed on the
               uncommitted regeneration; rerun after the commit)
api-check: generated files are stale; run 'make api' and commit:
 docs/contracts/mgmt-api.md | 1 +
 mgmt/api/v1/api.gen.go     | 9 ++++++---
make: *** [api-check] Error 1

$ make lint   (second run, generated files committed)
GOOS=linux go vet -tags 'e2edataplane e2edataplanevm' ./e2e/dataplane/...
go vet -tags e2equeues ./e2e/queues/...
go vet -tags e2eobs ./e2e/observability/...
go vet -tags e2emultimgmt ./e2e/multimgmt/...
check-secrets: ok
exit 0   (lint passed: api-check, compat-check, changes-check, gofmt, vet, staticcheck, vulncheck)
```
