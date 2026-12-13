Last update: 2026-12-12 PT. Request validation in mgmt's serving path (#970, #1045): built, verified, PR open.

# fix-v1-schema-validation: the spec is enforced, not described

Issues #970 (the spec's parameter patterns, enums, bounds, `required` and
`additionalProperties: false` were not enforced at runtime) and #1045 (the
FuzzV1Spec misses: 43 seeds, plus the spec drift of `Host.tiers: null` and
the proxying operations' unlisted 502). Maintainer decision (2026-12-13):
option 1 of #970, the kin-openapi validator in the serving path for every
`/v1` and `/mcp` operation, answering the typed `400 bad_request`.

## What's built

- `mgmt/api/v1/request.go`: `RequestValidator`, one per process
  (`SharedRequestValidator`, `sync.OnceValues`) over the embedded spec minus
  the OCI registry (`ServedSpec`), one `Route` per operation keyed by the
  mux pattern (`METHOD /path`), kin-openapi's compiled-schema cache
  (`JSONSchema2020Cache`), defaults not written into the request.
  `DescribeRequestError` renders the 400's message: one clause per problem,
  `parameter "limit" in query: minimum: got 0, want 1` or `request body at
  "/tiers": property "tiers" is missing`; the 2020-12 validator's errors
  are rendered by kind (a pattern or format mismatch names what was wanted,
  not the value), at most 4 problems, 240 bytes a clause.
- `mgmt/api/v1/byteformat.go`: the fast `byte` format validator is now the
  process-wide definition (`DefineStringFormatValidator`) instead of a
  per-validation option, so kin-openapi's cache of compiled validators
  applies (a per-validation format validator disables it).
- `mgmt/validate_requests.go`: `Server.specMiddleware`, installed as the
  generated server's middleware in `Handler()` (`mgmt/v1.go`): it runs
  inside the mux, after `TailnetHandler` (401), `roleGate` (403, tenant
  scope, the host identity gate, the host body caps) and the generated
  parameter binding, and before the handler. `validateSpec` caps the body
  (`http.MaxBytesReader`, 64 MiB, readJSON's limit) before kin reads it, and
  fails closed (500) for a pattern the spec does not have. `mcpHandler`
  calls it after its own gates (`mgmt/mcp.go`). Exempt bodies
  (`specBodyExempt`, parameters still validated): `PutReleaseArtifact` (raw
  bytes) and `AppendStoreJournal` (the stores' hot write path; numbers
  below).
- `api/openapi.yaml`: a **Validation** convention (what is enforced, the
  two exempt bodies, `/mcp`); `502 host_unavailable`
  (`components/responses/HostUnavailable`) on `GetWorkloadLogs`,
  `DecideApproval`, `QueryD1`, `ExportD1`; `MCPRequest` lists its `400` and
  `default`. `make api` regenerated `mgmt/api/v1/api.gen.go`,
  `hostd/mgmtapi/v1/client.gen.go`, `docs/contracts/mgmt-api.md`.
- `mgmt/v1.go` `hostView`: `tiers` is `[]`, never `null` (#1045 class 7);
  the spec's `tiers` (`minItems: 1`) is now enforced on `RegisterHost`.
- `mgmt/fuzz_v1spec_test.go`: every `accepted:*` miss is a regression
  (fatal without `TW_FUZZ_STRICT`); a body-only violation on an exempt
  operation is not a miss; the 502 allowance is gone (the spec lists it).
  `scripts/fuzz.sh`: the `mgmt FuzzV1Spec` SKIP line is removed.
- Tests: `mgmt/validate_requests_test.go` (the drift test: the validator's
  routes are exactly the served spec and every generated route, plus
  `/mcp`; one spec-violating request per constraint of every operation,
  derived from the spec, answered 400 by the validator; gate ordering 401,
  403 before any 400; message shapes; `Host.tiers`),
  `mgmt/api/v1/request_test.go`, `mgmt/validate_requests_bench_test.go`.
- `docs/errors.md` `bad_request`: the validator's refusals and their
  message. `changes/fix-v1-schema-validation.md` (`kind: security`,
  `upgrade: [protocol]`, as `check-changes` requires for a spec change).
- `security/LEDGER.md`: no open hypothesis row covers #970/#1045 (only the
  fixed `H-release-artifact-path` mentions it), so nothing to edit.

## Decisions and findings

- **Layering.** A few inputs the spec forbids used to reach a handler's own
  typed refusal; the validator now answers first, and the handler's check is
  the second layer. Tests updated accordingly: the release path audit deny
  (`TestReleaseArtifactPathConfined`: no `release_artifact_path` deny
  records, the validator refuses before the handler), `immutable_field` for
  a tenant patch of `tailnet`, `mint_mode_removed` for `wifClientID`
  (`UpdateTenant` has `additionalProperties: false`), `/mcp`'s `-32700` for
  a body that is not JSON (now the typed 400; the spec says so).
- **Content-Type.** A JSON body without `Content-Type` is refused (kin's
  media-type check). Every shipped client sends it (`tw`, hostd's client,
  the console, the generated client); three tests that sent raw bodies
  without it, an empty `{}` heartbeat or a deploy without a `bundle` were
  the tests' shortcuts and now send what clients send.
- **Hot operations (the lead's ~5% rule).** `BenchmarkSpecValidation`
  serves the request through the whole stack (LocalHandler, role gate, mux,
  validator, handler, store) with and without the validator
  (`Server.specValidationOff`); `BenchmarkRequestValidatorOnly` is the
  validator alone. Apple M5 Pro, SQLite in-process:

  | request | validated | unvalidated | validator alone |
  |---|---|---|---|
  | heartbeat (`PUT /v1/hosts/{id}/status`, 1 lease) | 96–104 µs | 90–94 µs | 4.6–4.7 µs (parameters only: 1.8 µs) |
  | 1 MiB journal append (`POST …/stores/kv/sessions/journal`) | 11.9 ms | 8.8–9.0 ms | 3.2 ms (parameters only: 0.17 ms) |

  Against Postgres (OrbStack container, `TW_TEST_API_POSTGRES=1`) the
  heartbeat request takes 1.9–5.4 ms in both modes; the validator's 5 µs
  is in the noise (about 0.1%).
  - `AppendStoreJournal`: 3.2 ms is a third of the handler's time (the body
    is JSON-decoded twice and the base64 of up to 2 MiB per entry checked),
    so its body is exempt; the handler enforces the body's limits itself
    (1–128 entries, `after` ≥ 0, 2 MiB per entry, 4 MiB per append,
    1024-byte `ckey`, a kv entry's kvwire encoding) and ignores unknown
    fields as before. Said in the spec's Validation convention, the
    exemption map and the fragment.
  - `ReportHostStatus` (the heartbeat): 4.7 µs is 5% of the whole request
    on SQLite, 8% end to end (the body copy for the handler), 0.1% on
    Postgres. Kept validated: the three `ReportHostStatus-accepted-body-*`
    seeds stay real regression tests, and the cost is 5 µs per heartbeat.
    Exempting it is one line in `specBodyExempt` if preferred.
- **`DisableSchemaErrorDetails()`** must not be combined with the
  2020-12 engine kin uses for an OpenAPI 3.1 document: every validation
  then fails with `ErrSchemaErrorDetailsWithJSONSchema2020`. Found because
  valid requests started failing; the strict seed run alone would not have
  caught it (400 is a refusal). Messages are built by `DescribeRequestError`
  instead.
- kin-openapi validates ref-less schemas with the 2020-12 engine
  (santhosh-tekuri/jsonschema/v6) and schemas with internal `$ref`s with
  its legacy visitor, so the two message styles both occur; `request.go`
  walks the error tree to the leaves and renders each by kind.
  `golang.org/x/text` and `jsonschema/v6` become direct dependencies
  (`go mod tidy`: two `// indirect` comments dropped).

## Verification

Commands run in this worktree (Go 1.27.5, macOS arm64):

```
$ TW_FUZZ_STRICT=1 go test -count=1 -run '^FuzzV1Spec$' -v ./mgmt/   # tail
    fuzz_v1spec_test.go:877: FuzzV1Spec: 113 operations, 345 requests
        spec-invalid requests from an admitted caller, by answer (#970; 400 bad_request = refused before the handler):
          …
          UpdateWorkloadPublic body:type                           400 bad_request x1
--- PASS: FuzzV1Spec (0.80s)
PASS
ok  	github.com/rosskukulinski/tailworks/mgmt	1.176s
```

In the #970 table every spec-invalid request from an admitted caller is
`400 bad_request`, except the ones a gate answers first: `GetHost` and
`ReportHostStatus path:id:pattern` as `403 forbidden` (the host identity
gate) and `GetTenant path:id:*` as 404 (the mux or the tenant gate). The
drift test sends 378 violations over 101 operations (the other 12 have no
constraint to break).

```
$ make lint   # tail
check-secrets-test: ok (11 fixtures)
check-secrets: ok
```

```
$ go test -count=1 ./cmd/tw/ ./internal/... ./hostd/...
(60 packages ok, none failing; hostd's tests run their real mgmt client
against a validating mgmt via hostd/hostdtest)
```

```
$ go test -run '^$' -bench 'SpecValidation|RequestValidatorOnly' -benchmem -count=3 ./mgmt/
BenchmarkSpecValidation/heartbeat/validated-18         	   12896	     94388 ns/op	   21945 B/op	     351 allocs/op
BenchmarkSpecValidation/journal1MiB/validated-18       	      99	  11952408 ns/op	22473024 B/op	     876 allocs/op
BenchmarkSpecValidation/heartbeat/unvalidated-18       	   13410	     88860 ns/op	   17319 B/op	     288 allocs/op
BenchmarkSpecValidation/journal1MiB/unvalidated-18     	     130	   9020359 ns/op	10559286 B/op	     685 allocs/op
BenchmarkRequestValidatorOnly/heartbeat-18             	  240626	      4779 ns/op	   10471 B/op	      77 allocs/op
BenchmarkRequestValidatorOnly/journal1MiB-18           	     367	   3199098 ns/op	11929441 B/op	     214 allocs/op
(one representative line per benchmark; the heartbeat rerun with -count=8 -benchtime=2s: validated 96.4–103.7 µs, unvalidated 89.8–94.0 µs, validator alone 4.6–4.7 µs, parameters only 1.7–2.5 µs; journal parameters only 0.16–0.22 ms)
```

```
$ make fuzz FUZZ=FuzzV1Spec FUZZ_TIME=120s
sh scripts/fuzz.sh
fuzz: 1 of 69 targets (shard 0 of 1), FUZZ_TIME=120s, -parallel 4, strict (TW_FUZZ_STRICT=1)
RUN   mgmt FuzzV1Spec
PASS  mgmt FuzzV1Spec  (162s, 94437 execs)
fuzz: 1 passed, 0 failed, 0 skipped (logs and inputs in fuzz-artifacts/)
```

```
$ go test -count=1 ./mgmt/... ./cmd/tw/ ./hostd/mgmtapi/...
ok  	github.com/rosskukulinski/tailworks/mgmt	26.407s
ok  	github.com/rosskukulinski/tailworks/mgmt/api/v1	0.576s
ok  	github.com/rosskukulinski/tailworks/mgmt/ui	0.581s
ok  	github.com/rosskukulinski/tailworks/cmd/tw	32.321s
ok  	github.com/rosskukulinski/tailworks/hostd/mgmtapi	0.158s
?   	github.com/rosskukulinski/tailworks/hostd/mgmtapi/v1	[no test files]
```

PENDING-PG

## Skipped

- `make e2e-compat`: needs a real tailnet and its credentials; not run here.

## Known gaps / next steps

- The `AppendStoreJournal` body is the one JSON body the validator does not
  check; a cheaper check (schema minus the `data` strings, or a streaming
  decoder) would let it back in.
- `make fuzz` nightly now fails on any `accepted:*` miss: a new operation
  whose handler is reached by a spec-invalid request is a regression, as
  intended.
