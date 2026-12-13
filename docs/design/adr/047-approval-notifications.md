# ADR-047: tenant notification webhooks, starting with `approval_requested`

**Date:** 2026-11-15
**Status:** Amended (2026-12-13, issue #878: the egress policy in §5).
Accepted 2026-11-16, built on master after v0.2.0: `tw notify`; results
in `status/approver-ux-issue-50.md`. Drafted as
`ADR-approval-notifications`.
**Updated 2026-12-09 (issue #533):** the CLI lists waiting approvals with
`tw approve` (no instance); the old list command is a hidden alias.
Builds on ADR-040 (Workflows and approvals) and ADR-045 (the
tenant's OTLP export, whose custody pattern it reuses).

**Context.**

- A Workflow that waits for an approval (ADR-040) is listed by
  `tw approve`, the admin UI and `GET /_tw/approvals`, and recorded as
  `approval_requested` in the host's audit chain. Nobody is told. An
  approval waits until someone happens to look, and the default timeout
  (24 hours) then rejects it.
- GitHub environment approvals and Vercel's rolling-release approvals notify
  the reviewer and link to the decision. The issue (#50) asked for either
  an `approval_requested` webhook or OTLP event carrying a deep link to the
  console row, or a documented recipe that notifies from the Workflow
  itself.
- Options considered:
  1. **An OTLP log event** through the tenant's existing OTLP export. No new
     setting, but it reaches people only through a collector pipeline with
     alert routing, which most small installs don't run. It is also emitted
     from the workload's node, which knows neither the console URL nor who
     should be told.
  2. **Only a recipe** (a `step.do` that calls a notifier before the wait).
     It works today and stays documented, but every app must repeat it,
     and the message can't carry a link the platform vouches for.
  3. **A tenant webhook that mgmt calls.** mgmt already receives every
     `approval_requested` record (host audit ingest), knows its own
     MagicDNS name for the deep link, and has custody for secrets. One
     setting per tenant covers every Workflow of every app.

**Decision.**

1. **One webhook per tenant, set by an admin.** `PUT
   /v1/tenants/{id}/notifications` with `{"webhook": {"url", "headers",
   "events"}}` (`tw notify set --webhook -`); `GET` (origin and header
   names only), `DELETE`, and `POST …/notifications/test` (`tw notify
   test`). Events today: `approval_requested` (the default). The list is
   one value per line in the spec so later events (`approval_timeout`,
   deploy failures) add cleanly.
2. **The config is a secret, kept in custody.** A chat webhook's path is
   its credential (Slack, Discord, Google Chat). The whole config lives in
   custody under `tw/<tenant>/notifications`, like the OTLP export; the
   store holds nothing. No API answer, log line or audit record carries the
   URL's path or query or a header value: only the origin
   (`https://hooks.slack.com`) and the header names.
3. **The trigger is mgmt's ingest of the host record.** When
   `IngestAudit` stores an `approval_requested` record, and the record's
   object is known (so tenant and workload come from mgmt's store, not
   from the record), mgmt sends the event in the background. A record is
   stored once per chain position, so each wait notifies once; a host
   retrying a batch does not notify twice. A record naming a workload other
   than its object's is ignored.
4. **The payload.** JSON `NotificationEvent`: `event`, `tenantID`,
   `workload`, `workflow`, `instance`, `step`, `facts`, `link`
   (`https://<mgmt>/ui/approvals?tenant=<id>#<instance>`), `cli`
   (`tw approve <workload> <instance> --workflow <name>`), `sentAt`, and a
   one-line `text`, which Slack, Mattermost and Google Chat incoming
   webhooks show as is. The link is a convenience, not a capability:
   whoever opens it still decides with their own tailnet identity and
   grants. Header `Tw-Event` names the event.
5. **Egress from mgmt.** mgmt dials the URL itself: a one-label name, a
   `*.ts.net` name or a Tailscale address over its tailnet node (since
   #878 also a name under the node's MagicDNS suffix, such as a Headscale
   `base_domain`); anything else over the host's network. Amended
   2026-12-13 (#878): the tenant admin picks the URL and the test reports
   the outcome, so mgmt must not be a proxy or a port scanner into the
   operator's network. On the host's network only public addresses are
   reached by default: loopback, private (RFC 1918, ULA), link-local
   (cloud metadata), CGNAT and reserved ranges (netd's `publicip`
   classifier, the same as B11's) and the mgmt machine's own addresses are
   refused before any connection, on the address actually dialled (the
   name is resolved, every answer checked, a name with one refused answer
   refused whole, and the checked addresses dialled). A tailnet name is
   resolved by mgmt's own node and must resolve to tailnet addresses, and
   the connection goes through the node's netstack only:
   `tsnet.Server.Dial` falls back to host DNS for a name MagicDNS doesn't
   know and to the host's network for an address that is no peer of the
   node (where a `100.x` address is the CGNAT network or the machine's own
   Tailscale client). Refused on that path: mgmt's own node (its addresses
   and the VIPs of the Tailscale Services it hosts, which its netstack
   delivers to mgmt's own listeners with mgmt as the caller), the
   Tailscale service address `100.100.100.100`, and the machine's own
   addresses; and a tailnet address is never dialled on the host's network
   (a name outside the tailnet that resolves to one). The operator
   re-enables a refused network with `tw-mgmt -webhook-allow` (`tw up
   --webhook-allow`); never mgmt's own node, `100.100.100.100`, or a
   tailnet address on the host's network. A refusal is one message
   (`refused by policy…`), in the test's answer and in the audit record,
   whatever the name resolved to and whichever rule refused it; the
   address and the reason go to mgmt's log. For a destination the policy
   allows, the tenant still sees the webhook's status or the transport's
   error, and how long the test took (the probe surface this accepts is in
   THREAT-MODEL B10). Redirects are not followed, and each attempt has a
   10 s timeout. `mgmt/webhook_dial.go`,
   `internal/mgmtd/webhooktailnet.go`.
6. **Delivery.** 3 attempts (2 s and 8 s apart). A final failure is
   audited (`notification_failed`, with the origin and the error, never
   the URL). Sets, deletes and tests are audited (`notification_put`,
   `notification_delete`, `notification_test`).

**Consequences.**

- Approvers learn about a waiting approval within seconds, with a link to
  the row, and need no tenant ID (`GET /v1/whoami` now names the
  caller's tenants; issue #50).
- Delivery is best effort and at most once per wait: a mgmt restart
  between ingest and delivery loses that notification (the approval is
  still listed). A durable outbox is not worth it until there is a second
  event that needs it.
- Per-app or per-person routing stays in the Workflow (the documented
  recipe), or in the receiving chat tool.
- Email is not sent directly: point the webhook at a mail-sending service's
  HTTP endpoint, or send from the Workflow.
- Since #878, a notifier on the operator's LAN or on the mgmt machine
  needs the operator's allowlist (`tw up --webhook-allow <cidr>`), and a
  tenant can't make mgmt probe the operator's network: a refused
  destination is one message, `refused by policy`, whatever the name
  resolved to.
