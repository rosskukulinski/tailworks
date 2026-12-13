Last update: 2026-12-13 10:22 PT. Revised on review: option (b) only (master's error detail for allowed destinations, one message for a refusal; the coarse outcome is gone), and tailnet names under the node's MagicDNS suffix.

# fix-webhook-ssrf-878: webhook delivery is no longer a proxy into the operator's network

Issue [#878](https://github.com/rosskukulinski/tailworks/issues/878)
(audit-2026-12, security-mgmt SM-01; ledger row `H-notify-ssrf`).
Decision (maintainer, 2026-12-13): option (b): refuse RFC 1918, ULA,
loopback, link-local and the host's own addresses by default, with an
operator allowlist (a tw-mgmt flag and a `tw up` setting), and document
the probe surface in THREAT-MODEL under B10. The first version also
coarsened the `notifications/test` outcome (option (c)'s extra); the
review dropped it (2026-12-13): a tenant keeps master's detail for a
destination the policy allows, and only a refusal is one message.

Two agents: the first wrote the change (commit `6c706b36`) and was cut
off before verifying it; the second reviewed it, closed the tailnet-path
gaps below, ran the suites, and then made the review's two changes (no
coarse outcome; names under the node's MagicDNS suffix).

## What's built

- `mgmt/webhook_dial.go` (new): the egress policy for tenants' webhooks.
  A webhook reaches a public internet address over the host's network, or
  a tailnet address that is not mgmt's own node through mgmt's node.
  Everything else is refused before any connection is made, on the
  address actually dialled: the name is resolved first, every answer is
  checked, a name with one refused answer is refused whole, only the
  checked addresses are dialled, and the host-network dialer's `Control`
  checks the connect address once more.
  - Host's network: `netd/publicip.Blocked` (the B11 SSRF classifier:
    loopback, unspecified, link-local unicast and multicast, multicast,
    RFC 1918 and ULA, broadcast, 0/8, CGNAT 100.64/10, 192.0.0.0/24,
    198.18/15, 240/4, the tailnet IPv6 range, NAT64, 6to4, Teredo,
    IPv4-compatible and discard ranges, Azure's wire server) plus this
    machine's interface addresses. With a tailnet node, a tailnet address
    is never dialled here (a name outside the tailnet that resolves to
    one), allowlist or not: the machine's own Tailscale client would
    carry it, as the machine.
  - Tailnet (one-label name, `*.ts.net`, a name under the node's MagicDNS
    suffix, `Config.TailnetDNSSuffix`, e.g. a Headscale `base_domain`, or
    a tailnet address): resolved by mgmt's node's own resolver, every
    answer must be a tailnet address, and the connection goes through the
    node's netstack only. Refused: mgmt's own node and this machine's own
    addresses.
  - mgmt's own node (`Config.TailnetSelf`, read at each delivery to a
    tailnet address): its addresses, AllowedIPs and the VIPs of the
    Tailscale Services it hosts (the `service-host` capability), which is
    what its netstack delivers to mgmt's own listeners with mgmt as the
    caller (a local admin). Refused on both paths, allowlist or not, and
    so is the Tailscale service address (100.100.100.100,
    fd7a:115c:a1e0::53), which the dialling node answers itself.
  - Redirects are never followed; a 3xx is reported as the webhook's
    answer.
- `internal/mgmtd/webhooktailnet.go` (new; was `webhookdns.go`): the
  node's side. `tailnetResolver` (LocalAPI `dns-query`, A and AAAA; a
  one-label name gets the MagicDNS suffix), `tailnetSelf` (node status),
  `tailnetOnlyDial` (`NetstackDialTCP` from the node's `tsdial.Dialer`).
  mgmtd wires them with one call next to `TailnetDial`, which also sets
  `Config.TailnetDNSSuffix` (the node's MagicDNS suffix).
- Operator opt-in: `tw-mgmt -webhook-allow <cidr,...>` (`mgmt.Config.
  WebhookAllow`, `mgmtd.Options.WebhookAllow`) and `tw up
  --webhook-allow` (`cmd/tw/up_webhookallow.go`: saved in tw.json as
  `webhookAllow`, kept by a later `tw up`, passed to mgmt in both
  layouts, refused by `tw up --join`; group "Isolation and egress").
- A refusal answers one message, `refused by policy: …`
  (`webhookRefused`), in `notifications/test` and in the
  `notification_test` / `notification_failed` audit records, whatever the
  name resolved to; the address and the reason go to mgmt's log only
  (`NotifyResult.detail`, unexported). Any other failure is reported as
  on master: the transport's error without the URL, or `webhook answered
  <status line>` (with `status`).
- Docs: ADR-047 amended (§5, a consequence; index row), THREAT-MODEL
  B10 (now "mgmt → host (push API) and mgmt → network (webhooks)", with
  the residual), `docs/security-model.md` Egress bullet,
  `docs/approvals.md`, the API description of PUT and POST …/test (`make
  api`), `docs/cli.md` (`make cli-docs`), `security/LEDGER.md`
  `H-notify-ssrf` fixed in place, `changes/fix-webhook-ssrf-878.md`
  (`kind: security`, `upgrade: [protocol]`: the spec's description text
  changed, so `check-changes` requires `protocol`; no field changed).

## Findings from the review (second agent)

The first commit resolved tailnet names with the node's resolver but
still dialled the answer with `TailnetDial` (`tsnet.Server.Dial`). At
tailscale.com v1.106.5 that dial (`tsdial.Dialer.dialOneUser`) uses the
node's netstack only for an address `PeerForIP` knows, and dials anything
else on the host's network. So:

1. A `100.x` address that is no peer of mgmt's node was dialled on the
   host's network, unchecked: the CGNAT network, or the machine's own
   Tailscale client, which would carry the webhook as the machine (often
   the operator's own identity), past both the host-side guard and
   `tag:tw-mgmt`'s grants. Fixed: `TailnetOnlyDial` (netstack only).
   `mgmtd.TestWebhookTailnetHooks` checks it on a hermetic tailnet;
   with `ts.Dial` wired instead, the test fails ("the tailnet-only dial
   connected to 127.0.0.1:…").
2. mgmt's own Service VIP (a replica's `svc:` address, H12) was not
   "own": the netstack registers hosted VIPs as local addresses
   (`UpdateNetstackIPs`), so a webhook to it reached mgmt's own API with
   mgmt's node as the caller, which `TailnetHandler` treats as the local
   operator. Fixed: `TailnetSelf` includes them, read at each delivery.
3. `100.100.100.100` and the machine's own Tailscale address were
   allowed on the tailnet path. Fixed: refused (the latter unless
   allowlisted). `100.100.100.100` is refused on every path, allowlist
   or not: without a tailnet node, an allowlist covering `100.64.0.0/10`
   would otherwise have sent it to the machine's own Tailscale client.
4. With an allowlist covering `100.64.0.0/10`, a dotted name resolving
   to a tailnet address went over the host's network. Fixed: never, when
   mgmt has a tailnet node.

## Decisions

- One shared classifier (`netd/publicip`) rather than a webhook-specific
  list, so B10 and B11 can't disagree; webhooks also refuse the machine's
  own addresses and mgmt's own node, which `publicip` doesn't know.
- The allowlist re-enables a refused network on either path, but never
  mgmt's own node, `100.100.100.100`, a non-tailnet answer for a tailnet
  name, or a tailnet address on the host's network.
- A one-label LAN name (`http://notifier/`) no longer works even with the
  allowlist: one label means a tailnet name, which must resolve to a
  tailnet node. LAN notifiers are named by IP or by a dotted name.
- A webhook to a tailnet address that no peer answers for now times out
  (netstack) instead of failing fast on the host's network: the tenant
  sees the timeout after the 10 s attempt timeout.
- Option (b) only (review, 2026-12-13): the coarse outcome (option (c)'s
  extra, in the first version) is dropped, so a tenant sees how an
  allowed destination failed, as on master. A refusal stays one message:
  the refusal is new in (b), and it must not say what the name resolved
  to.
- Names under the node's MagicDNS suffix are tailnet names (review,
  2026-12-13): on Headscale, `notifier.<base_domain>` went to the host's
  resolver and a 100.x answer was refused as a tailnet address on the
  host's network. The bare suffix itself is not a tailnet name.
- Residual (documented in B10, accepted by the decision): for an allowed
  destination (the public internet, or a tailnet peer of mgmt's node,
  dialled as `tag:tw-mgmt` with a fixed JSON POST and tenant-chosen
  headers), `notifications/test` reports the status, the transport's
  error and the timing. That includes hosts' push port (the event body
  is no push order).

## Tests

(Result lines below are verbatim excerpts, "…" marking elided lines; the
PR body has the same.) The machine was shared with other agents' suites;
each run started at a 1-minute load average under 16, given with it.

Revision on review (option (b) only; MagicDNS suffix), after merging
`origin/master` at `795c4fa4` (#1081, #1082, #1083, #1085, #1087; one
conflict, the THREAT-MODEL revision notes and B10/B11 boundary, both
kept):

- `make lint` (10:15, load 8.55): exit 0.
  ```
  ok  	github.com/rosskukulinski/tailworks/mgmt/api/v1	0.470s
  check-changes: ok (needs: protocol; found in changes/fix-webhook-ssrf-878.md)
  ok  	github.com/rosskukulinski/tailworks/e2e/compat	0.156s
  No vulnerabilities found.
  …
  check-secrets-test: ok (11 fixtures)
  check-secrets: ok
  make lint exit=0
  ```
- `go test -count=1 ./mgmt/ ./cmd/tw/ ./internal/mgmtd/` (10:16, load
  13.67): exit 0, no port exhaustion.
  ```
  ok  	github.com/rosskukulinski/tailworks/mgmt	22.623s
  ok  	github.com/rosskukulinski/tailworks/cmd/tw	20.908s
  ok  	github.com/rosskukulinski/tailworks/internal/mgmtd	6.494s
  go test exit=0
  ```
- `make test-docs` (10:17, load 13.99): exit 0.
  ```
  ok  	github.com/rosskukulinski/tailworks/docs	0.299s
  ok  	github.com/rosskukulinski/tailworks/agent	0.121s
  ok  	github.com/rosskukulinski/tailworks/internal/catalog	0.058s
  ok  	github.com/rosskukulinski/tailworks/internal/compatdoc	1.116s
  ok  	github.com/rosskukulinski/tailworks/cmd/tw	0.446s
  make test-docs exit=0
  ```
  `TestCLIReferenceUpToDate` passes, so no help text changed (`make
  cli-docs` not needed).
- The same three passed on the revision before that merge (`b66b20fc`:
  `make lint` at load 15.06; `mgmt` 22.682s, `cmd/tw` 21.814s,
  `internal/mgmtd` 7.104s; `make test-docs`).
- Mutation check for the suffix: with the dialer ignoring
  `TailnetDNSSuffix` (a `go test -overlay`, the worktree untouched),
  `TestWebhookTailnetPath` fails:
  ```
  --- FAIL: TestWebhookTailnetPath (0.08s)
      webhook_dial_test.go:235: http://tw-mgmt.hs.example/ui: {Delivered:false Status:0 Error:no such host detail:}
      webhook_dial_test.go:278: http://chat-bot.hs.example/hook: {Delivered:false Status:0 Error:no such host detail:} dialed [], want 100.111.0.2:80
      webhook_dial_test.go:288: http://tw-mgmt.hs.example/ui with the tailnet range allowed: {Delivered:false Status:0 Error:no such host detail:}
  FAIL	github.com/rosskukulinski/tailworks/mgmt	0.444s
  ```

Before the revision (first review, `7987d190`):

- `TW_MM_PG_NAME=tw-mm-pg-878 TW_MM_PG_PORT=55478 make e2e-multimgmt`
  (09:11, load 14.18): exit 0.
  ```
  --- PASS: TestMM_S11_HostFailover (50.24s)
  --- PASS: TestMM_S12_SmartPlacement (3.62s)
  PASS
  ok  	github.com/rosskukulinski/tailworks/e2e/multimgmt	1333.041s
  e2e-multimgmt exit=0
  ```
  (Top-level results only, artifact-path lines omitted.) 26 passed, 0
  failed: S1-S6, S7a, S8-S12, Soak, H01-H04, H06-H08, H11, H13, H14,
  H16, H24 and I3Check. Not rerun for the revision: the delivery wiring
  doesn't change (the error text and the tailnet-name rule do).
- `make lint`, the three packages and `make test-docs` passed then too,
  before and after merging `ea4a2918` (#1084).
- Mutation check for the netstack-only dial: with `ts.Dial` wired in as
  the webhook dial instead, `mgmtd.TestWebhookTailnetHooks` fails:
  ```
  --- FAIL: TestWebhookTailnetHooks (2.70s)
      webhooktailnet_test.go:193: the tailnet-only dial connected to 127.0.0.1:59584
      webhooktailnet_test.go:198: the tailnet-only dial reached the host's 127.0.0.1
      webhooktailnet_test.go:203: the tailnet-only dial took a name
      webhooktailnet_test.go:206: the tailnet-only dial took udp
  FAIL	github.com/rosskukulinski/tailworks/internal/mgmtd	3.028s
  ```

Not run:

- `make test-pg`: not needed (no store or migration change).
- `make e2e-upgrade`: the only upgrade-relevant path is
  `api/openapi.yaml`, and only its description text changed (no field,
  no wire change).
- Full `make test`: left to CI (the three packages above, plus
  `test-docs`, cover the change).

Note: the first agent's unit run collided with three other agents' suites
on the same machine (load average 55) and failed with 50 `connect: can't
assign requested address` (ephemeral-port exhaustion), including in the
new webhook tests that dial a loopback sink. The runs above had none.

## Gaps and next steps

- `tw status` / `tw doctor` don't show the allowlist yet (tw.json has it).
