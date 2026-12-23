Last update: 2026-12-22 PT. A Worker's fetch() reads at most 1 MiB of an answer's headers (`netd.UpstreamHeaderMax`), 502 `dial_failed` over it; the webhook client, mgmt's clients of hosts and the exit node's DoH client read at most 64 KiB (#1122).

# egress-header-cap-1122

Issue #1122, option 1 (the maintainer accepted the recommendations), an
audit-2026-12 follow-up found while fixing #1115.

## What changed

- `netd/registry.go`: each object's egress transport (`o.tr`) sets
  `MaxResponseHeaderBytes: netd.UpstreamHeaderMax` (1 MiB). Over it,
  net/http stops reading and closes the connection; the egress proxy
  answers `502 dial_failed` with net/http's error, which names the cap.
- `mgmt/answer_headers.go` (new): `answerHeaderMax` (64 KiB), set on the
  webhook client (`webhook_dial.go`) and mgmt's clients of hosts
  (`approvals.go`, `d1.go` twice, `logs.go`, `placement_service.go`,
  `service.go`).
- `hostd/exitnode.go`: `exitNodeDoHHeaderMax` (64 KiB) on the DoH client.
- `netd/upstreamtest`: `CheckCapCode`, `CheckCap` for a proxy that
  answers with another code.
- Docs: `docs/limits.md` "Requests" row for egress answers;
  `docs/errors.md` `dial_failed` When/Fix. `security/LEDGER.md` row
  `H-egress-answer-header-cap` after `H-app-answer-header-cap`.

## Finding

workerd's own `fetch()` already refuses an answer head somewhere between
256 KiB and 512 KiB ("message head is too large", thrown to the Worker),
measured with this branch's harness. So on the workerd tier the 1 MiB
cap bounds what netd (in hostd) reads and holds; the Worker sees the
502 only for heads over 1 MiB. Other tiers' HTTP egress through the
proxy get the 1 MiB cap directly.

## Tests run

- `go test -run TestEgressHeaderCap ./netd/`: pass. Mutation (cap
  removed from `o.tr`): fails (200 over the cap; the Worker gets
  workerd's exception, 599).
- `go test -run TestWebhookHeaderCap ./mgmt/`: pass. Mutation (cap
  removed from the webhook client): fails (delivered).
- `make lint`: exit 0. `make changes-check`: ok (no upgrade-relevant
  paths changed), so no `changes/` fragment.
- `make test` (mbp runner): exit 0.
- `make e2e-compat` (tailnet 1, mini): `--- PASS: TestE2ECompat`,
  85 PASS, 7 XFAIL, no FAIL or XPASS; `ag-mcp-worker-auth` skipped (needs
  `TW_TEST_ACME=1`).
- `make e2e-multimgmt` (mbp runner): three runs on the mbp runner. **Run 1:** 10 chaos scenarios failed because replicas refused to start ("replicas sharing a store must share custody": another setec URL in the same store). That is the harness environment, not this change: no custody or startup code is touched here. **Run 2:** every scenario passed (S1 to S11, Soak, H01, H02 and the rest, 27 PASS) except `TestMM_S12_SmartPlacement`, whose first `POST /v1/tenants` timed out awaiting headers. **Run 3** (`MM_RUN=TestMM_S12_SmartPlacement`): `--- PASS` (10.12s). S12 also passed in run 1.
