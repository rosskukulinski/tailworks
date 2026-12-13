Last update: 2026-12-13 12:10 PT. hostd answers a failed approval delivery only with catalog codes; docs/errors.md has ctx.container's codes, is sorted, and its order and source column are tested; ADR-029 amended (#1104).

# fix-error-catalog-round2-1104

Issue #1104, the follow-ups from #1103 (#1095, #1096). Five items, one
branch.

## 1. hostd's decision delivery

What was wrong: `decideApproval` (`hostd/approvals.go`) delivers a
decision through tailworks' runtime inside the workload (`inst.admin`,
`cf.tw.kind = "approval"`; platform.js `deliverApproval`). When the
runtime didn't answer 200, hostd answered with the runtime's code
(`upstream_unavailable` if it had none) and its message, at `errStatus`'s
status for that code (502 for a code hostd doesn't know). Both of hostd's
decision surfaces did: the node's own
`POST /_tw/approvals/<workflow>/<instance>` (an approver on the workload's
node) and the push API mgmt's `DecideApproval` proxies to. In a microVM the
runtime runs in the guest, so that code and text are the tenant's to pick,
including the codes only hostd's own checks answer (`cap_missing`,
`no_identity`, `approval_not_pending`), which mgmt then passed on as
hostd's.

What changed:

- `hostd/approvals_delivery.go` (new), `deliveryError`: the runtime's
  `bad_request` (the Workflow engine refused the event), `unknown_object`
  (no such instance) and `upstream_unavailable` pass on with its message
  (one `approval delivery: ` prefix). Any other answer is
  `503 upstream_unavailable` "approval delivery: workload refunds answered
  418 teapot_error": the status and the code, made printable and capped at
  64 runes (`printable`, the same as mgmt's), never the runtime's text. No
  code: "answered 500 Internal Server Error" (Go's status text). No
  answer: "did not answer". The host log gets a warning, "approval not
  delivered", with the runtime's status, code and message (printable,
  the message through `netd.Redact` and capped).
- `hostd/approvals.go`: the pass-through block is one call to it. mgmt is
  unchanged: everything hostd answers here is a code `hostError` passes on.
- `docs/errors.md` (`upstream_unavailable`) and `docs/approvals.md` say so.
- `security/LEDGER.md`: `H-approval-host-error` edited in place
  (hypothesis, source, status, tests). No new row.

## 2. ctx.container's codes

`js/packages/tailnet/src/container.ts` answers an intercepted request
with no registered handler `502 intercept_unavailable` (body `code` and
`tw-error`), and throws `container_error` when the host's error answer has
no code. They now have docs/errors.md entries (`Thrown in the Worker · SDK`
and `502 · SDK`). They are not added to `TailnetErrorCode`: a container
call throws Cloudflare's plain `Error`, whose `.code` is the host's
container code (hostd's `ctrError` codes, not in the union either) or
`container_error`. A comment above `err()` in container.ts says this. No
generated file changes: esbuild drops the comment, so `hostd/gen/js/tw-rt.js`
is unchanged (`TestRuntimeEmbedFresh` passes), and `errors.ts` is
hand-written.

`docs.TestErrorCodesHaveCatalogEntries` scans container.ts: `code: "…"`,
`"tw-error": "…"` and `code … ?? "…"`, at least 3 codes.

## 3. ADR-029

The status line starts `Amended (2026-12-13, issue #1104): …` before the
original `Accepted (2026-11-16, …)`, as ADR-047/049/052 do, and the index
row's status is `Amended (2026-12-13): …`. D6 step 4 keeps its text and
gets an inline **Amended** paragraph: the preflight's name check is
ownership (`mgmt.Deploy` and `mgmt.PreflightBundle`,
`409 public_name_owned`, `mgmt/publicnames.go`, H10; a host's create of the
public node is refused the same way); the reserved names (`tw-mgmt`, names
starting `tw-host`) are refused before the tenant gate (`400 bad_request`);
MagicDNS de-duplication is hostd's check after the public node joins
(listener kept closed, a log line, a `deny` audit record with
`public_name_taken`), never an answer to the deploy.

## 4. errors.md order

Commit 678134c3 only moves entries (20 lines out, the same 20 lines in):
`queue_limit`, `queue_unavailable`, `storage_purging`,
`store_journal_gone`, `store_limit`, `unknown_object`, `unknown_queue`.
The drift test now fails when an entry's code doesn't sort (byte order)
after the one before it, which catches a duplicate too.

## 5. Source column (optional item): done

Each source in the drift test names its component (`mgmt` for the
`ErrorCode` enum and `errf` codes, `hostd`, `netd`, `SDK` for
container.ts), and the entry's source column (its text before **When:**)
must name it as a word. `TailnetErrorCode` is exempt: the SDK carries
codes others answer (`public_name_taken` is never thrown). Six entries
needed fixing: `already_stopped` (mgmt, MCP `undeploy`),
`bootstrap_failed`, `identity_pending`, `killed`, `unknown_store` and
`unknown_workload` (hostd). The legend now says what "platform" and "SDK"
mean.

## Tests

All on macOS arm64, 2026-12-13, on the branch at 565bc9e2. origin/master
was still 0c62717d (#1103), so there was nothing to merge.

- `make lint`: ok (`check-changes: ok (no upgrade-relevant paths
  changed)`, staticcheck, govulncheck "No vulnerabilities found",
  `check-secrets: ok`).
- `make test`, started at a 1-minute load average under 16: exit 0
  (5:33). 75 Go packages ok under `-race`, the `TestPanicIsolation` run
  ok, and the JS suites 7/7, 11/11, 76/76, 16/16 and 3/3.
- `make test-docs`: ok. The `docs` package runs
  `TestErrorCodesHaveCatalogEntries` and `TestADRIndex`.
- `make templates-typecheck test-sdk` (container.ts changed, a comment):
  every template ok (npm install, `tsc --noEmit`, `tw types --check`), and
  `e2e/sdk` ok, `TestWorkflowApprovals` and `TestRefundApprovalTemplate`
  included.
- `go test -run TestRuntimeEmbedFresh ./hostd/gen/`: pass (tw-rt.js is
  unchanged).

Checked to fail without the fix:

- `hostd.TestApprovalDeliveryCodes` with master's `hostd/approvals.go`
  fails on both surfaces. The runtime's `teapot_error`, `cap_missing`,
  `no_identity`, `approval_not_pending` and control-character code are
  answered with their text. No code, no answer and a bare
  `upstream_unavailable` get the message "approval delivery: ". The
  engine's refusal gets "approval delivery: approval delivery: …". The
  log lines are missing. Only `gone` and `busy`, which pass on unchanged,
  pass.
- `go test ./docs/` with master's `docs/errors.md`: five "comes after"
  errors. With the `intercept_unavailable` entry removed, with
  `container_error` out of order, and with hostd taken out of `killed`'s
  source column: one error each.

Not run: `make test-pg` and `make e2e-multimgmt` (no mgmt code changed).
`make e2e-compat` (the runtime bundle and platform.js are unchanged).
`make e2e-upgrade` (`check-changes` finds no upgrade-relevant path).
`make cli-docs` (no command, flag or help text changed).

## Found, not fixed

- `inst.admin` (`hostd/workload.go`) reads the runtime's answer with
  `io.ReadAll`, no cap, within the client's 10 s timeout. A microVM guest
  could answer a delivery (or another admin call) with a large body. The
  approval path now logs at most 64 runes of the code and 512 of the
  message, but the read itself is unbounded.
- `inst.admin` returns status 0 and no body on a transport error, so a
  delivery that didn't reach the runtime says only "did not answer"; the
  cause isn't logged.
- ADR-029 D6 step 3 (the public node's netmap HTTPS and Funnel flags,
  `https_required` / `funnel_required`): `https_required` is in no source
  file, and `funnel_required` is tw's policy preflight answer
  (`cmd/tw/public.go`), so step 3 as written may not be built either. Not
  checked further; #1104 is about step 4.
- Still open from #1103: mgmt's logs proxy (`mgmt/logs.go`) and store
  admin proxy (`mgmt/d1.go` `storeAdmin`) put the host's text in mgmt's
  message (codes are mgmt's own; tw escapes the text).
