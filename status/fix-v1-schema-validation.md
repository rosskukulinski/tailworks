Last update: 2026-12-13 09:28 PT. Merged origin/master (v0.9.0); the validator met #879's audit ts and three test shortcuts (fixed); lint, unit, test-pg, e2e-upgrade and the FuzzV1Spec campaign green, make test and e2e-multimgmt green after the fixes and one load-flake rerun; PR #1083 open.

# fix-v1-schema-validation: the spec is enforced, not described

Issues #970 (the spec's parameter patterns, enums, bounds, `required` and
`additionalProperties: false` were not enforced at runtime) and #1045 (the
FuzzV1Spec misses: 43 seeds, plus the spec drift of `Host.tiers: null` and
the proxying operations' unlisted 502). Maintainer decision (2026-12-13):
option 1 of #970, the kin-openapi validator in the serving path for every
`/v1` and `/mcp` operation, answering the typed `400 bad_request`.

## 2026-12-13: merge with master, verification

- **Merge** of `origin/master` (57 commits, v0.9.0). The one conflict was
  `scripts/fuzz.sh`'s SKIP list: master removed the #922 and #1005 lines
  (fixed), this branch the `mgmt FuzzV1Spec #1045` line, so the list is now
  empty. `api/openapi.yaml` merged cleanly; `make api` reproduced the
  textual merge of the three generated files byte for byte.
- **#879 meets #970.** Master's `TestAPIAuditIngestClampsTS` (#879) posted
  a host record with `ts: "yesterday"` and expected it kept with
  `tsClamp: invalid`. `AuditRecord.ts` is `format: date-time` in the spec,
  so the validator now refuses that batch (`400 bad_request`, `request body
  at "/records/0/ts": …`), before `IngestAudit`. The handler's `invalid`
  clamp stays the second layer for a date-time Go does not read: kin's
  format check (its RFC 3339 pattern and the date) admits a leap second
  (`2016-12-31T23:59:60Z`) and a lowercase `t` or `z`, which `time.Parse`
  refuses. The test's invalid case is now the leap second, kept and noted
  end to end; a new check asserts that `"yesterday"` is refused, the
  message names the field and not the value, and nothing of that batch is
  stored. The `AppendAudit` and `AuditIngest.tsOriginal` descriptions and
  the package comment of `mgmt/audit_ingest_checks.go` say which layer
  answers which `ts`. The rest of #879 is unchanged (a stale `servedBy`
  and an out-of-window `ts` are still kept with mgmt's note); an honest
  hostd formats `ts` with `time.RFC3339Nano`, which always passes.
- **`internal/inproc`** (found by `make test`):
  `TestClientIsHostPrincipal` heartbeated as the embedded host without
  `containers`, so the body had `"containers": null`, which the spec does
  not allow (`400 bad_request: request body at "/containers": Value is not
  nullable`). It was the test's shortcut: hostd always sends the list
  (`host.go`, `containerLedger.running`, an empty list when none run; the
  same in v0.7.0 and v0.8.0, so hosts of the previous releases are not
  refused while mgmt is upgraded first). The test now sends what hostd
  sends.
- **`e2e/multimgmt`** (found by `make e2e-multimgmt`, 24 of 26 green):
  the two failures were the harness's own requests, now refused before the
  handler. H06 registered its fake host with a top-level `pushURL`, which
  the spec's `HostRegistration` (`additionalProperties: false`) does not
  have (`property "pushURL" is unsupported`); hostd sends `push: {url |
  port}` (`mgmtapi.RegisterHost`, the same in v0.7.0 and v0.8.0) and the
  handler maps both alike, so H06 now sends `push.url`. H24's
  `setupTenant(0, 0)` sent `registrationsPerMinute: 0` to mean "the
  default", below the spec's minimum of 1; `setupTenant` now leaves the
  field out for 0, which gets mgmt's default as before. Both scenarios
  pass on rerun. The raw `/v1` request bodies of the e2e suites not run
  here (dataplane, docluster, locks, queues, observability, coldid,
  real/mgmt: tenant, deployment, rollback, promotion, object create and
  ready patch, telemetry, D1 query, store recover, secret, R2 references,
  upgrade plan, heartbeat) went through `RequestValidator` in a throwaway
  test with realistic values: all admitted.
- **Release note**: the fragment no longer lists `store_limit` among the
  codes the validator now answers first: the journal append's body is
  exempt (`660da7af`), so its handler's `store_limit` for a long `ckey`
  stands.

Commands run in this worktree after the merge (Go 1.27.5, macOS arm64).
The final code is `453366e8`; a block says when it ran on an earlier
commit (`496544c4` is the #879 fix, `ba5dbdcf` the inproc fix; the
commits after each touched only tests elsewhere).

```
$ make lint   # head and tail, on 453366e8 (and green on 496544c4 before it)
go tool oapi-codegen -config api/oapi-codegen.server.yaml api/openapi.yaml
go tool oapi-codegen -config api/oapi-codegen.client.yaml api/openapi.yaml
go run ./api/render -in api/openapi.yaml -out docs/contracts/mgmt-api.md
go test -count=1 ./mgmt/api/...
ok  	github.com/rosskukulinski/tailworks/mgmt/api/v1	0.483s
…
check-changes: ok (needs: protocol; found in changes/fix-v1-schema-validation.md)
…
No vulnerabilities found.
…
check-secrets-test: ok (11 fixtures)
check-secrets: ok
(exit 0)
```

```
$ TW_FUZZ_STRICT=1 go test -count=1 -run '^FuzzV1Spec$' -v ./mgmt/   # tail, on 496544c4
    fuzz_v1spec_test.go:877: FuzzV1Spec: 113 operations, 345 requests
        spec-invalid requests from an admitted caller, by answer (#970; 400 bad_request = refused before the handler):
          …
          UpdateWorkloadPublic body:type                           400 bad_request x1
--- PASS: FuzzV1Spec (0.59s)
PASS
ok  	github.com/rosskukulinski/tailworks/mgmt	0.952s
(346 seeds pass: the 303 generated ones and the 43 committed ones of #1045)
```

```
$ go test -count=1 ./mgmt/... ./cmd/tw/ ./hostd/mgmtapi/...   # on 453366e8 (and green on 496544c4)
ok  	github.com/rosskukulinski/tailworks/mgmt	23.772s
ok  	github.com/rosskukulinski/tailworks/mgmt/api/v1	0.346s
ok  	github.com/rosskukulinski/tailworks/mgmt/ui	0.402s
ok  	github.com/rosskukulinski/tailworks/cmd/tw	104.359s
ok  	github.com/rosskukulinski/tailworks/hostd/mgmtapi	0.151s
?   	github.com/rosskukulinski/tailworks/hostd/mgmtapi/v1	[no test files]
```

Its first run, before the #879 fix, failed only
`TestAPIAuditIngestClampsTS` (`POST /v1/audit: 400 … request body at
"/records/5/ts": string doesn't match the format "date-time"`).

```
$ TW_TEST_PG_NAME=tw-test-pg-970 make test-pg   # tail, on 496544c4
    --- PASS: FuzzV1Spec/ReportStoreStatus-accepted-body-required (0.00s)
    --- PASS: FuzzV1Spec/UpdateTenant-accepted-body-required (0.00s)
ok  	github.com/rosskukulinski/tailworks/mgmt	112.545s
full log: /tmp/tw-test-pg-970.log
(exit 0. The store run before it: ok mgmt 120.060s. 135 top-level tests
passed over the two runs, none failed; TestAPIAuditIngestClampsTS passed
in both, the second time with the API on the Postgres store)
```

```
$ make e2e-upgrade   # tail, on ba5dbdcf (upgrade-relevant: the spec; a v0.8.0 host talks to this mgmt until it is upgraded too)
upgrade-from: upgrading from v0.8.0, the newest published release
TW_UPGRADE_FROM="v0.8.0" go test -tags e2eupgrade -count=1 -v -timeout 20m ./e2e/upgrade/...
=== RUN   TestUpgradePreviousToCandidate
    upgrade_test.go:82: previous release: v0.8.0 (0.8.0)
2026/12/13 09:04:19 STUN server listening on 127.0.0.1:58564
    upgrade_test.go:240: previous release 0.8.0 serving: count 2 on h1-counter.ttest.ts.net
    upgrade_test.go:360: upgraded 0.8.0 → 0.9.0: DO storage, node identity and the store survived
--- PASS: TestUpgradePreviousToCandidate (49.12s)
PASS
ok  	github.com/rosskukulinski/tailworks/e2e/upgrade	49.396s
```

`make test`, first run (after `npm ci && make deps`; this worktree had no
`node_modules`): every package passed except `internal/inproc`, whose fix is
above; make stopped there, before the `twtestpanic` run and `test-js`:

```
--- FAIL: TestClientIsHostPrincipal (1.43s)
    inproc_test.go:90: heartbeat: mgmt: bad_request: request body at "/containers": Value is not nullable
FAIL
FAIL	github.com/rosskukulinski/tailworks/internal/inproc	3.679s
…
ok  	github.com/rosskukulinski/tailworks/hostd	321.959s
…
make: *** [test-go] Error 1
```

`make test`, second run (`ba5dbdcf`, the inproc fix; 1-minute load 15 at
the start, 25 to 40 during it from the other worktrees' suites): every
package passed, `internal/inproc` included, except one hostd test with a
2-second wall-clock window that the load overran (no mgmt request in it:
an ingress handler and a fake workerd); it passes alone, and hostd passed
whole in the first run. make stopped there again, so its last two steps
ran by hand:

```
--- FAIL: TestStallFenceOpenConnections (2.64s)
    stallfenceconn_internal_test.go:59: before the stall: "", EOF
FAIL	github.com/rosskukulinski/tailworks/hostd	271.036s
…
ok  	github.com/rosskukulinski/tailworks/internal/inproc	3.849s
ok  	github.com/rosskukulinski/tailworks/cmd/tw	125.876s
ok  	github.com/rosskukulinski/tailworks/mgmt	179.353s
…
make: *** [test-go] Error 1

$ go test -race -count=3 -run '^TestStallFenceOpenConnections$' ./hostd/
ok  	github.com/rosskukulinski/tailworks/hostd	8.105s
$ go test -race -count=1 -timeout 10m -tags twtestpanic -run 'TestPanicIsolation' ./hostd/
ok  	github.com/rosskukulinski/tailworks/hostd	4.296s
$ make test-js   # tail
ℹ tests 3
ℹ pass 3
ℹ fail 0
(exit 0; its five node --test runs: 7, 11, 76, 16 and 3 passed, 0 failed)
```

```
$ TW_MM_PG_NAME=tw-mm-pg-970 TW_MM_PG_PORT=55470 make e2e-multimgmt   # tail (on 496544c4)
--- PASS: TestMM_S11_HostFailover (51.86s)
=== RUN   TestMM_S12_SmartPlacement
    s12_test.go:23: artifacts: …/e2e/multimgmt/results/20261213T171017Z-S12
--- PASS: TestMM_S12_SmartPlacement (3.76s)
FAIL
FAIL	github.com/rosskukulinski/tailworks/e2e/multimgmt	1452.647s
FAIL
make: *** [e2e-multimgmt] Error 1
(24 passed: S1–S6, S7a, S8–S12, Soak, H01–H04, H07, H08, H11, H13, H14,
H16, I3Check; 2 failed, the harness's own requests:)
    h06_test.go:63: r0 PUT /v1/hosts/h1: 400 <nil> {"code":"bad_request","message":"request body: property \"pushURL\" is unsupported",…}
--- FAIL: TestMM_H06_KillPushAcrossReplicas (15.10s)
    h24_test.go:50: r0 POST /v1/tenants: 400 <nil> {"code":"bad_request","message":"request body at \"/registrationsPerMinute\": number must be at least 1",…}
--- FAIL: TestMM_H24_SecretWritesAcrossReplicas (4.55s)

$ TW_MM_PG_NAME=tw-mm-pg-970 TW_MM_PG_PORT=55470 make e2e-multimgmt MM_RUN='TestMM_H06_KillPushAcrossReplicas|TestMM_H24_SecretWritesAcrossReplicas'   # on 453366e8, the fix
    h06_test.go:111: kill via r0 (host registered with r0): host learned in 60ms via "push"; …
    h06_test.go:111: kill via r1 (host registered with r0): host learned in 15ms via "push"; …
--- PASS: TestMM_H06_KillPushAcrossReplicas (11.48s)
    h24_test.go:85: 0 acknowledged secret writes lost across 4 rounds of 2 concurrent puts through 2 replicas
--- PASS: TestMM_H24_SecretWritesAcrossReplicas (13.70s)
PASS
ok  	github.com/rosskukulinski/tailworks/e2e/multimgmt	25.472s
```

```
$ make fuzz FUZZ=FuzzV1Spec FUZZ_TIME=120s   # on ef454e9a (the code of 453366e8)
fuzz: 1 of 69 targets (shard 0 of 1), FUZZ_TIME=120s, -parallel 4, strict (TW_FUZZ_STRICT=1)
RUN   mgmt FuzzV1Spec
PASS  mgmt FuzzV1Spec  (167s, 203222 execs)
fuzz: 1 passed, 0 failed, 0 skipped (logs and inputs in fuzz-artifacts/)
(exit 0; no new corpus input)
```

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
- **Hot operations (a budget of about 5% of the request).** `BenchmarkSpecValidation`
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

## Verification before the merge (2026-12-12)

Commands run in this worktree (Go 1.27.5, macOS arm64), before merging
master; the runs after it are in the 2026-12-13 section above:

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

`make test-pg` and `make e2e-multimgmt` ran after the merge (2026-12-13
section above).

## Skipped

- `make e2e-compat`: not run (the AGENTS.md table does not ask for it for
  this change, and it is one of the suites a branch may skip).
- The feature suites the AGENTS.md table does not ask for here
  (`e2e-dataplane`, `e2e-docluster`, `e2e-locks`, `e2e-queues`,
  `e2e-observability`, `e2e-placement`): not run. The raw `/v1` bodies they
  send were checked with the validator instead (above); their other
  traffic is `tw` and hostd, which `make test`, `e2e-multimgmt` and
  `e2e-upgrade` exercise against the validating mgmt.

## Known gaps / next steps

- The `AppendStoreJournal` body is the one JSON body the validator does not
  check; a cheaper check (schema minus the `data` strings, or a streaming
  decoder) would let it back in.
- `make fuzz` nightly now fails on any `accepted:*` miss: a new operation
  whose handler is reached by a spec-invalid request is a regression, as
  intended.
- Not changed here (response side, #1045 class 8): `CreateRollback`
  answers two codes the spec's `ErrorCode` enum lacks, `no_rollback_target`
  (the `dryRun` gap FuzzV1Spec logs) and `bundle_pruned`; both are in
  `docs/errors.md`. The suites do not catch them because the `specGaps`
  entry `"delegation_exceeds_parent"` (`mgmt/api_test.go`) is stale: that
  code is in the enum now, and kin's "value is not one of the allowed
  values [...]" message lists the whole enum, so the entry matches, and
  logs as known, every response whose code is outside it. The fix: add the
  two codes, drop the entry, and see what else the response checks then
  report.
