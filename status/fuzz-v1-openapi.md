# fuzz-v1-openapi: FuzzV1Spec, differential fuzz of mgmt's /v1 and /mcp against the OpenAPI document

Last update: 2026-12-12 PT. Harness, 43 committed seeds, a 3-minute campaign
and two issues (#1045, #1046) for issue #950
(security/audit-2026-12/fuzzing.md §5). PR #1042.

## What changed

- `mgmt/fuzz_v1spec_test.go`: `FuzzV1Spec`. One `testEnv` per process; an
  input is (operation, principal, path parameters, query, body); the request
  goes through `Server.TailnetHandler` as one of eight tailnet callers
  (local, admin, host, tenant-admin, mcp, user, unregistered host, nobody).
  Oracle: no panic; the status is listed for the operation or is one the
  stack produces before any handler (401, 403, 400, 404, 405; 307 only for a
  non-canonical path); the body validates against the spec's schema for that
  status; a request the spec forbids (parameter `pattern`, `enum`, bounds;
  request body schema) is answered 4xx, never 2xx (`accepted:<where>:<rule>`)
  and never 5xx (`server-error`). Misses are logged by default and fatal
  under `TW_FUZZ_STRICT=1`; `TW_FUZZ_MISSES=<dir>` writes one corpus file per
  (operation, kind). `-v` prints the #970 table: what answered each
  spec-invalid request from an admitted caller (`400 bad_request` = refused
  before the handler). Fixtures (tenant, registered host, deployment, object,
  queue, KV store, secret) are recreated by `ensureFixtures` after every
  mutation that succeeded; a host registration the fuzzer rewrote is reset.
  Outbound network is closed (no tailnet dial, a failing registry client,
  webhook URLs re-pointed after every notification write).
- `mgmt/testdata/fuzz/FuzzV1Spec/`: 43 seeds: one per (operation, miss kind)
  found (42), named `<Operation>-<kind>`, plus
  `AppendStoreJournal-before-GetKVValue-server-error`, which writes the
  entry that `GetKVValue-server-error` then reads. Generated from the
  in-code seeds with `TW_FUZZ_MISSES`, so every one is readable.
- `mgmt/api_test.go`, `hostlive_test.go`, `store_test.go`,
  `mintmodes_test.go`: test helpers take `testing.TB` so the target can
  build an env with its `*testing.F`.
- `scripts/fuzz.sh`: SKIP line for `mgmt FuzzV1Spec` (#1045, #1046): the
  strict seed run fails on the committed seeds until the findings are fixed.

## Results

- `go test -count=1 -run '^FuzzV1Spec$' ./mgmt/`: `ok 0.846s` (113
  operations, 345 requests: 302 in-code seeds and 43 committed; no fixture
  failures).
- `TW_FUZZ_STRICT=1 go test -count=1 -run '^FuzzV1Spec$' ./mgmt/`: `FAIL
  0.768s`, 88 failing seeds: the 42 committed miss seeds and the 46 in-code
  seeds of the same classes. Expected: 41 classes are #1045, `GetKVValue
  server-error` is #1046.
- `TW_FUZZ_MISSES=... go test -run '^$' -fuzz '^FuzzV1Spec$' -fuzztime 3m -parallel 4 ./mgmt/`:
  `ok 183.001s`, 103,618 execs, 117 new interesting inputs (504 total), no
  panic, no new 5xx; 41 (operation, kind) classes, three of them new against
  the 45 s campaign before it (61,706 execs, 41 classes):
  `CreateDeployment accepted:body:properties` and `accepted:body:required`
  (`tenAntID` satisfies `tenantID` on a dry run) and `GetWorkloadPublic
  accepted:path:workload:pattern` (a workload name outside its pattern is
  answered 200, like a workload that does not exist).
- `go test -count=1 ./mgmt/`: `ok 14.492s`. `make lint`: ok.

## Findings

42 (operation, kind) classes, 22 operations; no panic.

- #1046 (bug, agent-ready): `GetKVValue` answers `500 internal` after
  `AppendStoreJournal` wrote a non-kvwire entry to a kv store.
- #1045 (needs-decision, the #970 measurement): one path `pattern` violation
  answered 2xx (`GetWorkloadPublic`); six query parameters outside their
  enum, bounds or length (`ListAudit`, `ListObjects`, `ListKVKeys`,
  `ReadStoreJournal`, `DeleteObject`); required bodies accepted empty or
  without required fields on 11 operations, four of them because Go's JSON
  decoder matches field names case-insensitively; unknown properties
  accepted on 12 operations despite `additionalProperties: false`; body
  values outside `minimum`, `minItems` or `enum` on five; `POST /mcp` with a
  body that is not an object answered 200 with a JSON-RPC error;
  `RegisterHost` without `tiers` answers a `Host` with `tiers: null`
  (response-schema). Spec drift logged as known gaps: `502
  host_unavailable` from the four operations that proxy to a host;
  `CreateRollback` `dryRun`'s error code (the suite's `specGaps`).
- Path `pattern` violations on eleven other operations reach the handler and
  are answered 4xx by a lookup; the release-artifact routes (#959), queues,
  stores and secrets refuse them first; the host identity gate refuses
  `GetHost` and `ReportHostStatus` for a host.

## Gaps

- The campaign ran 3 minutes on one machine; `make fuzz` (nightly) skips the
  strict run of this target until #1045 and #1046 land, so longer campaigns
  need `make fuzz FUZZ=FuzzV1Spec` by hand.
- The registry (`/v2`) operations are out of scope (#950 names `/v1` and
  `/mcp`); `MCPStream` (GET /mcp) is covered only by its 405.
- The full `make test` ran in CI only (other branches were building on this
  machine).
