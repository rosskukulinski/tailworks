Last update: 2026-12-13 10:14 PT. ErrorCode lists every code mgmt answers (CreateRollback's no_rollback_target and bundle_pruned were missing); specGaps is empty; a drift test checks mgmt's errf codes against ErrorCode and docs/errors.md (issue #1088).

# fix-errorcode-drift-1088

Issue #1088 (bug, audit-2026-12; architecture workstream, spec drift,
follow-up to #970 / #1045 and PR #1083).

## What was wrong

- `CreateRollback` (`POST /v1/tenants/{id}/workloads/{workload}/rollbacks`)
  answers `409 no_rollback_target` and `409 bundle_pruned`
  (`mgmt/rollback.go`). Both are in `docs/errors.md` and in the operation's
  description; the `ErrorCode` enum lacked them.
- No test noticed. `specGaps` (`mgmt/api_test.go`) logs instead of failing
  any spec violation whose message contains one of its strings, and its
  first entry was `"delegation_exceeds_parent"`, a code that is in
  `ErrorCode`. An enum violation's message quotes every allowed value (and
  prints the schema), so that entry matched, and hid, every `ErrorCode`
  violation. The entries were stale from the start: the commit that added
  them (c662ee17, M11) also added those values to the spec.

## specGaps, entry by entry

| Entry | Verdict |
|---|---|
| `"delegation_exceeds_parent"` | Stale: in `ErrorCode`. Matched every `ErrorCode` violation. Removed. |
| `"credential"`, `"obo_root"`, `"object_update"` | Stale: all three are in `AuditKind`. Each matched every `AuditKind` violation. Removed. |
| `property "detail"` | Stale: `AuditRecord.detail` is `oneOf: [object, string]`, so a host record's string detail validates. Removed. |
| `response 410: response header "Tw-Error"` | Live, fixed in the spec. A spawn whose parent is no longer live answers `410 delegation_invalid` without a tombstone (`mgmt/service.go`; documented in `docs/errors.md` and in `ErrorCode`'s table: "parent unknown (404) or dead (410)"), but `CreateObject`'s 410 was the shared `Gone` response, whose `Tw-Error` is `const: killed`. `CreateObject` now has its own 410: `Tw-Error` is `killed` or `delegation_invalid`, the body `TombstoneError` (its `tombstone` was already optional for this case). The other six operations keep `Gone`. Removed. |

`specGaps` is now empty. Its comment says to fix the spec or the server
rather than add an entry, and that an entry must name its operation and
clause, never text an enum error quotes. The mechanism stays (the
FuzzV1Spec harness reads it too).

## Newly unhidden

With `specGaps` empty, the mgmt suite and the FuzzV1Spec seed corpus
report exactly two kinds of violation, both fixed:

- the rollback 409s (`TestV1DeployHistoryRollback` and
  `TestAuthzRollbackIsAdminOnly`: six violations, `no_rollback_target` and
  `bundle_pruned`, with and without `dryRun`), fixed by the enum;
- the 410 above (`TestAPIEndToEnd`).

Checked both ways: with the two enum values removed again, the two rollback
tests fail on their 409s; with them, they pass.

## The drift test

`mgmt/errorcodes_test.go`, `TestErrorCodesInSpecAndCatalog`
(cmd/tw/errors_catalog_test.go is the CLI-side precedent):

- every literal code mgmt passes to `errf` (103 codes in 569 calls) is in
  `ErrorCode`, except `already_stopped`, which only the MCP server's
  undeploy tool answers, as a JSON-RPC tool result outside `/v1`
  (`errorCodesOutsideV1`, checked for staleness);
- every one of those codes and every `ErrorCode` value has a
  `### <code>` entry in `docs/errors.md`, where each error's `doc_url`
  points;
- `ErrorCode`'s description table and its enum list the same codes.

It found, and this branch fixes:

- the two rollback codes missing from `ErrorCode`;
- five `ErrorCode` values with no row in its table: `audit_key_required`,
  `audit_object_foreign`, `bad_host_sig`, `public_ingress_not_allowed`,
  `unknown_workload`;
- ten mgmt codes with no `docs/errors.md` entry, so their `doc_url`
  anchor led nowhere: `audit_key_required`, `audit_object_foreign`,
  `bad_host_sig`, `container_quota_exceeded`, `public_ingress_not_allowed`,
  `registry_unavailable`, `service_api_failed`, `tier_unavailable`,
  `too_many_secrets`, `unknown_secret`. Each now has When and Fix, written
  from the code that answers it.

Also: the `service_conflict` entry described only the CLI's meaning (a
systemd unit for another state dir); mgmt answers it for a Tailscale
Service name that is taken, which it now covers too.

## Commands and results

All on the branch merged with `origin/master` (795c4fa4), 2026-12-13.

```
$ go test -count=1 ./mgmt/            # specGaps emptied, before the 410 fix
--- FAIL: TestAPIEndToEnd
    spec: POST /v1/objects: response 410: response header "Tw-Error" doesn't match schema: … value must be 'killed' … "delegation_invalid"
(five other FAILs were "connect: can't assign requested address", ephemeral-port
exhaustion on a loaded machine; they pass alone:)
$ go test -count=1 -run '^(TestWorkloadLogsReplicas|TestListFiltersTagHumanWorkload|TestPolicyApplyService|TestV1RoleMatrix|TestPreflightConnectsPort)$' ./mgmt/
ok  	github.com/rosskukulinski/tailworks/mgmt	1.118s

$ go test -count=1 -run '^FuzzV1Spec$' -v ./mgmt/   # specGaps empty: no misses
ok  	github.com/rosskukulinski/tailworks/mgmt	0.987s

# The two enum values taken out again (then restored):
$ go test -count=1 -run '^(TestV1DeployHistoryRollback|TestAuthzRollbackIsAdminOnly)$' ./mgmt/
--- FAIL: TestAuthzRollbackIsAdminOnly   (1 × spec: … response 409: … Error at "/code": value is not one of the allowed values …)
--- FAIL: TestV1DeployHistoryRollback    (5 × the same)
$ go test -count=1 -run '^TestErrorCodesInSpecAndCatalog$' ./mgmt/
    rollback.go answers bundle_pruned, which ErrorCode lacks: …
    rollback.go answers no_rollback_target, which ErrorCode lacks: …
--- FAIL: TestErrorCodesInSpecAndCatalog

# With the fix:
$ go test -count=1 -run '^(TestAPIEndToEnd|TestV1DeployHistoryRollback|TestAuthzRollbackIsAdminOnly|TestErrorCodesInSpecAndCatalog)$' -v ./mgmt/
--- PASS: TestErrorCodesInSpecAndCatalog (0.06s)
--- PASS: TestAuthzRollbackIsAdminOnly (0.36s)
--- PASS: TestV1DeployHistoryRollback (0.38s)
--- PASS: TestAPIEndToEnd (0.43s)

$ make api && git status --short        # no diff
$ make lint
check-changes: ok (needs: protocol; found in changes/fix-errorcode-drift-1088.md)
No vulnerabilities found.
check-secrets: ok                       # exit 0
$ make test                             # exit 0; 76 Go packages ok, no FAIL
ok  	github.com/rosskukulinski/tailworks/netd	99.880s
ok  	github.com/rosskukulinski/tailworks/cmd/tw	203.681s
ok  	github.com/rosskukulinski/tailworks/mgmt	251.353s
ok  	github.com/rosskukulinski/tailworks/hostd	394.127s
ok  	github.com/rosskukulinski/tailworks/hostd	3.664s   (twtestpanic)
npm test: 7 + 11 + 76 + 16 + 3 pass, 0 fail
$ make e2e-upgrade                      # api/openapi.yaml is upgrade-relevant (protocol)
upgraded 0.8.0 → 0.9.0: DO storage, node identity and the store survived
ok  	github.com/rosskukulinski/tailworks/e2e/upgrade	32.459s
$ make site
site: links and anchors OK (133 pages)
$ make api-lint                         # not in make lint or CI
❌ Validation failed with 5 errors and 1 warning.   # the same 5 + 1 on origin/master
```

Not run: the other suites in the AGENTS.md table (`test-pg`,
`e2e-multimgmt`, `e2e-placement`, …). This branch changes no store,
replica, placement, Queues, observability or JS code, only the spec, its
generated code, docs and mgmt tests.

## Found, not fixed

- `DecideApproval` passes a host's error code through unchecked
  (`mgmt/approvals.go` `hostError`, default case). hostd's
  `/v1/approvals/decide` can answer `503 upstream_unavailable` (the workload
  has no running instance) or any code the workload's admin endpoint
  returns, and mgmt forwards it as its own `/v1` error, outside
  `ErrorCode`. The drift test covers literal codes only. Fixing it means
  choosing between listing the pass-through codes in `ErrorCode` and
  mapping unknown ones (for example to `host_unavailable`).
- hostd's and the SDK's codes have the same docs drift this branch fixed
  for mgmt. Without a `docs/errors.md` entry: hostd `bad_secret_name`,
  `capacity_exhausted`, `container_running`, `create_not_admitted`,
  `public_create_denied`, `public_request`, `quota_unavailable`,
  `secrets_unsupported_tier`; SDK (`js/packages/tailnet/src/errors.ts`)
  `create_not_admitted`, `header_too_large`, `not_public`,
  `payload_too_large`, `public_create_denied`, `public_name_taken`,
  `public_request`, `upgrade_not_allowed`. The same test, pointed at
  `hostd/*.go` `apiError{Code: …}` and the SDK's `TailnetErrorCode`, would
  catch them.
- `docs/errors.md` `host_unavailable` says `503 · cli`, but mgmt answers it
  `502` too (its text does cover the mgmt case); `no_logs` says `cli` only,
  but mgmt answers it too.
- `make test-docs` doesn't run the new test (it is in `./mgmt/`), so a
  docs-only branch that drops a heading mgmt needs passes until the next
  full `make test`.
- `make api-lint` (Redocly; not part of `make lint` or CI) fails on master
  and on this branch with the same 5 errors and 1 warning (the `/v2/`
  trailing slashes, two registry operations without a 4XX, the unused
  `NotificationEvent`, `MCPStream` without a 2XX); nothing new.
