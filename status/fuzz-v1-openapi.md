# fuzz-v1-openapi: FuzzV1Spec, differential fuzz of mgmt's /v1 and /mcp against the OpenAPI document

Last update: 2026-12-12 PT. Harness, 40 committed seeds and the first
campaigns are in (issue #950, security/audit-2026-12/fuzzing.md §5). The
3-minute campaign, the follow-up issues and the remaining gates are being
added on this branch.

## What changed

- `mgmt/fuzz_v1spec_test.go`: `FuzzV1Spec`. One `testEnv` per process;
  an input is (operation, principal, path parameters, query, body); the
  request goes through `Server.TailnetHandler` as one of eight tailnet
  callers (local, admin, host, tenant-admin, mcp, user, unregistered host,
  nobody). Oracle: no panic; the status is listed for the operation or is
  one the stack produces before any handler (401, 403, 400, 404, 405; 307
  only for a non-canonical path); the body validates against the spec's
  schema for that status; a request the spec forbids (parameter `pattern`,
  `enum`, bounds; request body schema) is answered 4xx, never 2xx
  (`accepted`) and never 5xx (`server-error`). Misses are logged by default
  and fatal under `TW_FUZZ_STRICT=1`; `TW_FUZZ_MISSES=<dir>` writes one
  corpus file per (operation, kind). `-v` prints the #970 table: what
  answered each spec-invalid request from an admitted caller.
- `mgmt/testdata/fuzz/FuzzV1Spec/`: 40 seeds, one per (operation, miss
  kind) found, named after it; `AppendStoreJournal-before-GetKVValue-server-error`
  sets up the 500 that `GetKVValue-server-error` reads.
- `mgmt/api_test.go`, `hostlive_test.go`, `store_test.go`,
  `mintmodes_test.go`: test helpers take `testing.TB` so the target can
  build an env with its `*testing.F`.
- `scripts/fuzz.sh`: SKIP line for `mgmt FuzzV1Spec` (the strict seed run
  fails on the committed seeds until the findings are fixed).

## Results

- `go test -count=1 -run '^FuzzV1Spec$' ./mgmt/`: `ok 1.822s`; 113
  operations, 299 requests, 47 logged misses, no fixture failures.
- `TW_FUZZ_MISSES=... go test -run '^$' -fuzz '^FuzzV1Spec$' -fuzztime 45s -parallel 4 ./mgmt/`:
  PASS, 61,706 execs, 41 (operation, kind) classes, no panic, one 5xx.
- Findings: one 5xx (`GetKVValue` 500 after a non-kvwire journal entry),
  one response-schema violation (`RegisterHost` without `tiers` answers
  `tiers: null`), and spec-invalid requests accepted on 20 operations
  (query enums and bounds, empty or incomplete required bodies, unknown
  properties including case-insensitive field names, body bounds and enums,
  MCP bodies that are not objects). Path `pattern` violations reach the
  handlers on eleven operations and are answered 4xx by a lookup; the
  release-artifact routes (#959), queues, stores and secrets refuse them
  first. Issues follow.

## Next

3-minute campaign; file the issues and point the harness at them;
`TW_FUZZ_STRICT=1` seed run, `go test -count=1 ./mgmt/`, `make lint`.
