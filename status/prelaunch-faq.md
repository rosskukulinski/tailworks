# prelaunch-faq

Last update: 2026-12-12 PT. `docs/faq.md`: the 20 questions newcomers ask first (#857).

## What's built

- `docs/faq.md`: 20 short answers, each ending with links to the doc that
  has the detail. Linked from README.md's Docs section, `docs/README.md`'s
  "Start here by role" and `llms.txt`. `tw docs search faq` and
  `tw docs search questions` return `faq.md` first.

## Findings

- **Control plane or internet down (question 20)** was not documented. From
  the code: running nodes keep serving (netd keeps the netmap cache for
  this, `netd/rejected.go`); a host restarting while control is
  unreachable keeps its nodes' identities (`netd/rejoin.go`, network
  errors don't count as a rejection); a new object's node can't join, its
  egress fails closed with `identity_pending` after 20 s
  (`hostd/egressgate.go`), and minting retries 429/5xx without limit but
  marks the object failed (`bootstrap_failed`) after 5 other errors
  (`mgmt/service.go`). No test simulates a control-plane outage; the FAQ
  says so.
- A tenant admin can deploy but can't write the tailnet policy
  (`mgmt:TestPolicyApplyAdminOnly`); the FAQ's admin answer says so.
- The download sizes in INSTALL.md are being re-measured in #863, so the
  FAQ links them rather than repeating numbers. WSL2 wording ("untested")
  matches #863. Discussions (#859) aren't on yet, so the FAQ doesn't point
  to them.
- Two contradictions found on the way are fixed in the #864 branch
  (`prelaunch-newcomer-contradictions`): the caller grant on Headscale, and
  `connect()` listed as missing in wrangler.md.

## Tests

- `sh scripts/docs-only.sh`: docs-only.
- `make lint-docs test-docs`: pass.
- `go run ./cmd/tw docs search faq`: `faq.md#frequently-asked-questions` first.
