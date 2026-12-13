Last update: 2026-12-13 11:20 PT. DecideApproval passes on only the decision path's host codes (#1096); docs/errors.md covers hostd, netd and SDK codes, checked by a test make test-docs runs (#1095).

# fix-error-catalog-1095-1096

Issues #1096 (security, audit-2026-12, security-mgmt / architecture) and
#1095 (docs/errors.md coverage), one branch. Both build on PR #1094
(#1088).

## #1096: what was wrong

`DecideApproval` (`POST /v1/tenants/{id}/workloads/{w}/approvals/{wf}/{instance}`)
proxies the decision to the host holding the Workflow. `hostError`
(`mgmt/approvals.go`) mapped four host codes and, in its `default` case,
passed the host's code, status (or 502 under 400) and message on
unchanged. So `/v1` answered codes outside `ErrorCode` (hostd's
`503 upstream_unavailable` when the workload has no running instance, and
any code the workload's admin endpoint returned), and the empty-code case
put the host's own HTTP reason phrase (`resp.Status`) in mgmt's message.

hostd's decision path (`hostd/approvals.go` `decideApproval`,
`approvalsDecideHandler`) answers: `bad_request` (bad JSON; an instance
waiting for several approvals and no `step`), `no_identity`,
`unknown_object`, `approval_not_pending`, `cap_missing` (with `missing`
and `snippet`), `upstream_unavailable` (no running instance; a delivery
failure without a code), and whatever code the platform's or a microVM
guest's admin endpoint answers to the delivery (`approval delivery: …`).

## #1096: what changed

- `hostError(host, resp)` passes on only those codes, each at its own
  status: `bad_request` 400, `cap_missing` 403 (with `missing` and
  `snippet`), `no_identity` 403, `unknown_object` as `404 not_found`,
  `approval_not_pending` 409, `upstream_unavailable` 503. A body with no
  code is `502 host_unavailable` "host h1 answered 500 Internal Server
  Error" (Go's status text, not the host's reason phrase); any other code
  is `502 host_unavailable` "host h1 answered 418 teapot_error", the code
  made printable and capped at 64 bytes (`printable`,
  `mgmt/upgrades_downgrade.go`). The host's text is never in it.
- `api/openapi.yaml`: `upstream_unavailable` in `ErrorCode` (table row and
  enum, one per line, after `host_unavailable`); `host_unavailable`'s row
  covers the new case; `DecideApproval` documents the codes mgmt passes on
  and has a `503` response (`Tw-Error: upstream_unavailable`). `make api`.
- `tw`: `printErr` already escaped the message and detail lines. It now
  also escapes the code (an older mgmt passes a host's on), the fix lines
  (a host's `cap_missing` snippet) and the trace ID. `tw approve` escapes
  an approval's status (the host answers it) in the list and after a
  decision. `--json` already went through `termsafe.JSON`.
- docs: `host_unavailable` is `502 · mgmt, cli` (it said `503 · cli`) and
  lists mgmt's cases (logs, store commands, approvals, the new mapping);
  `upstream_unavailable` gains the decision case; docs/approvals.md says
  which host answers `tw approve` shows.
- security/LEDGER.md: one row, `H-approval-host-error` (after
  `H-inflight-fair`).

## #1095: what changed

- docs/errors.md entries, in sorted position, each naming who answers it
  (verified in the source first): `bad_secret_name`,
  `secrets_unsupported_tier` (hostd, fail the deploy: `deploy_failed`
  detail), `capacity_exhausted`, `quota_unavailable`, `container_running`,
  `container_not_running`, `container_start_failed`, `exec_failed`,
  `not_listening` (hostd containers), `create_not_admitted`,
  `public_create_denied`, `public_request` (hostd, platform, SDK),
  `public_name_taken` (hostd: an audit `deny` record and the host log,
  not an HTTP answer), `not_public`, `payload_too_large`,
  `header_too_large`, `request_timeout`, `upgrade_not_allowed` (netd's
  public listener). The issue's list plus five the wider scan found:
  `container_not_running`, `container_start_failed`, `exec_failed`,
  `not_listening` (hostd `ctrError`) and `request_timeout` (netd).
- `no_logs`: `404 · mgmt, hostd, cli` with the linked-machine case;
  `rate_limited`: `429 · mgmt, netd` with public ingress's limits.
- `docs/errorcodes_test.go`, `TestErrorCodesHaveCatalogEntries` (package
  docs, so `make test-docs` runs it with `./docs/...`, and `make test`
  too): every code in the `ErrorCode` enum, mgmt's literal `errf` codes,
  hostd's `apiError{Code: …}`, `ctrError(…)` and logs/R2 writer literals,
  netd's `Code…` constants and the SDK's `TailnetErrorCode` has a
  `### <code>` entry, and every entry has a **When:** and a **Fix:**.
  Each source has a minimum count, so a stale pattern fails. It reads the
  sources as files (`../mgmt/*.go`, …), so test-docs builds no mgmt test
  code. CLI codes stay in cmd/tw's `TestDocRefCheckErrorCodes`.
- `mgmt/errorcodes_test.go`: the docs half moved out; the rest is
  `TestErrorCodesInSpec` (enum and table agree, every `errf` code is in
  `ErrorCode`).

## Tests


All on macOS arm64, on the branch merged with origin/master at 19328c53
(#1097), 2026-12-13.

- `make api`: no diff after the last spec edit.
- `make lint`: ok (`check-changes: ok (needs: protocol; found in
  changes/fix-error-catalog-1095-1096.md)`, staticcheck, govulncheck,
  check-secrets).
- `make test`: exit 0. Every Go package ok (76, under `-race`), the
  `TestPanicIsolation` run ok, the JS suites 7/7, 11/11, 76/76, 16/16, 3/3.
  The first run was stopped part-way to change the spec, then rerun
  whole (load average under 16 both times).
- `make test-docs`: ok; it runs `docs.TestErrorCodesHaveCatalogEntries`.
- `make e2e-upgrade` (the spec change is upgrade-relevant): from v0.8.0,
  `--- PASS: TestUpgradePreviousToCandidate (29.39s)`.
- `go test -run '^(TestDecideApprovalHostCodes|TestErrorCodesInSpec)$' ./mgmt/`
  and `go test -run '^TestRT_I5_ApproveErrorTerminalInjection$' ./cmd/tw/`: pass.
- After merging origin/master again at 342438f5 (#1099, e2e/multimgmt and
  a status file only): `make api` no diff, `make lint` ok,
  `make test-docs` ok. `make test` and `make e2e-upgrade` were not rerun
  for that merge (it touches none of this branch's code).

Checked to fail without the fix:

- `mgmt.TestDecideApprovalHostCodes` with master's `mgmt/approvals.go`:
  fails (`teapot: got 418 teapot_error …, want 502 host_unavailable "host
  h1 answered 418 teapot_error"`, same for `catalog`, `not-a-code`,
  `no-code`), and the spec validator reports the 418 and the codes outside
  `ErrorCode`. The test also validates the old pass-through answer itself
  and expects it to fail.
- `cmd/tw.TestRT_I5_ApproveErrorTerminalInjection` with master's
  `cmd/tw/main.go`: fails (`down: raw control byte 0x1b`, the trace ID);
  with master's `cmd/tw/approve.go`: fails (the status in `tw approve`'s
  list reaches the terminal raw).
- `make test-docs` with the `no_rollback_target` (mgmt), `container_running`
  (hostd), `request_timeout` (netd) and `public_name_taken` (SDK) entries
  removed and `not_listening`'s `**Fix:**` unmarked: exit 2, one error per
  case, each naming who answers the code.

Not run: `make test-pg` and `make e2e-multimgmt` (no store, migration or
replica-wide mgmt code changed: `DecideApproval` is a per-request proxy),
`make templates-typecheck test-sdk` (no `js/packages` change),
`make cli-docs` (no command, flag or help text changed;
`TestCLIReferenceUpToDate` passes).

## Found, not fixed

- mgmt's logs proxy (`mgmt/logs.go`): a host error other than
  `unknown_workload` / `no_logs` becomes `502 host_unavailable` whose
  message carries the host's HTTP reason phrase and message. The store
  admin proxy (`mgmt/d1.go` `storeAdmin`) answers `503 store_unavailable`
  with the host's code and message in its text. Codes are mgmt's own (no
  contract drift); tw escapes the text.
- hostd's own `POST /_tw/approvals/<wf>/<instance>` (an approver on the
  workload's node) answers a delivery error with whatever code the
  workload's admin endpoint returned (`decideApproval`'s
  `apiError{Code: e.Code}`), so that surface can answer codes outside the
  catalog.
- The SDK's container module answers `intercept_unavailable` (502) and a
  fallback `container_error`; neither is in `TailnetErrorCode` or
  docs/errors.md, and the drift test doesn't scan `container.ts`.
- `public_name_taken` is never an HTTP answer (an audit `deny` record and
  the host log); ADR-029 lists a deploy-preflight name check with that
  code, which mgmt doesn't do.
- docs/errors.md's pre-existing ordering slips (`queue_*` after
  `remote_unsupported`, `store_journal_gone`/`store_limit`,
  `storage_purging` near the end, `unknown_object`/`unknown_preview`,
  `unknown_queue`/`unknown_store`) were left alone. The source column is
  not checked by any test, and other entries may still under-name their
  components.
