Last update: 2026-12-09 PT. Linked `tw status` reports a failed list as unknown, not empty (#670).

## What changed

- `remoteStatus` (`cmd/tw/up.go`) dropped the errors from the hosts and
  deployments lists, and `s.tenants()` dropped the tenants list's error, so
  a failed request read as an empty list: "healthy · 0 deployments". The
  lists now go through `remoteStatusLists` (`cmd/tw/status_remotelists.go`).
  A failed list prints as `✗ … unknown: could not list them: <error>`, the
  verdict is unhealthy, the command exits `unhealthy` naming the list, and
  `--json` carries `tenantsError`, `hostsError` or
  `tenants[].deploymentsError` with `healthy: false` (schema updated,
  additive; `cli-json` upgrade tag).
- mgmt's `GET /v1/deployments` dropped any deployment whose view failed to
  load, so a store error could also yield a short 200. It now skips only
  `not_found` (deleted since the list) and returns any other error.

## Why the list failed in the flake

Not confirmed (the test log didn't keep the response). Ruled out: mgmt's
per-caller rate limit. The linked CLI is one caller with 100 req/s
sustained and a 200 burst; the whole test sends far fewer than 200 requests
from it, and `tw deploy`'s readiness poll is 10 req/s. The 256 in-flight
gate isn't reachable either. Left: a transport error on the CLI's
per-process tsnet node, or a store error in mgmt under load (503
`store_unavailable` or 500), which before this change could also come back
as a 200 with the deployment left out. Now either shows in the failure
message (checkStatus prints the status output).

Retry: the CLI has no retry helper for 429/503 with Retry-After
(`mgmtapi.Error` doesn't keep the header). One for idempotent GETs in
`hostd/mgmtapi` would be the place; not done here.

## Tests

- `go test ./cmd/tw -run TestRemoteStatusListFails` (new; each of the three
  lists failing with 503, plus all working): pass.
- `go test ./cmd/tw -run 'TestCLILink$'`: pass (30 s).
- `go test ./mgmt -run Deployment`: pass.
- `make lint`: pass.
- `make test` via mbp-test.sh: stopped at the 30-minute limit (most of it
  spent waiting for a free mbp slot). Every package it reached passed (47
  packages, including `cmd/tw` in 192 s). The rest of the run is in CI.
- `go test ./mgmt/... ./schema/... ./hostd/mgmtapi/...`: pass.
- Skipped `make test-pg` and `e2e-multimgmt`: no store or migration change,
  and the mgmt edit is one read handler's error path.
