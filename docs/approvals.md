# Workflows and approvals by tailnet identity

tailworks runs [Cloudflare Workflows](https://developers.cloudflare.com/workflows/)
(`workflows` in `wrangler.jsonc`, `WorkflowEntrypoint`, the Agents SDK's
`AgentWorkflow`) on workerd's built-in engine. A Workflow can pause until a
person approves it. On tailworks **an approval is a decision made by a specific
tailnet identity**: tailworks checks the approver's tailnet grant before it
delivers the decision, the Workflow sees who decided (verified over
WireGuard), and the audit log records it. There is no approval link to
forward and no token to leak.

The design is [ADR-040](design/adr/040-workflows-approvals.md).
The template `tw init refunds --template refund-approval` is a working
example.

## Workflows

Declare them as on Cloudflare:

```jsonc
// wrangler.jsonc
"workflows": [{ "name": "refund", "binding": "REFUND_WORKFLOW", "class_name": "RefundWorkflow" }]
```

`env.REFUND_WORKFLOW` works in the Worker and in Durable Objects (both
object modes): `create`, `createBatch`, `get`, and on an instance `status`,
`pause`, `resume`, `terminate`, `restart`, `sendEvent`. Inside `run()`,
`step.do` (with retries, timeouts and backoff), `step.sleep`,
`step.sleepUntil` and `step.waitForEvent` behave as on Cloudflare.

- Each instance is a SQLite-backed Durable Object in the workload's
  Durable Object storage, on the host holding the workload's lease. It has
  no tailnet node of its own; a Workflow's outbound `fetch()` leaves as the
  workload node.
- Instances survive a hostd restart and a redeploy. After a restart, a
  `run()` runs again from the start: completed steps return their stored
  results without running again, and waits keep their deadlines. A failed
  step retries from that step.
- A move doesn't take instances along (see [Moves](#moves)).

### Under faults

The data-plane chaos loop (`e2e/dataplane:TestDataplaneWorkflows`,
nightly in `make e2e-dataplane`) runs instances through steps, a sleep, an
event wait and an approval while it kills hostd and workerd, crashes hostd
alone, stalls the host, cuts it off from mgmt, restarts mgmt and redeploys.
Measured there:

| Guarantee | Result |
|---|---|
| A completed step's stored result comes back on every replay and is never recomputed; no step's side effect happens after the step completed (W1) | held: 0 violations over 655 completed steps and 275 replays of `run()` in one run |
| A step that throws retries from itself, not from the start (W1) | held for every planned failure |
| A sleep ends no earlier than its deadline and no later than the deadline plus the time a fault kept the instance down (+10 s); an event or approval wait ends after its send (W2) | held; the longest was 12.4 s after the deadline, inside a 13 s stall |
| One `approval_requested` per wait, one decision per approval, and the Workflow sees the accepted decision and its verified approver (W3) | held after [#561](https://github.com/rosskukulinski/tailworks/issues/561). A hostd crash can lose the last few seconds of audit records, `approval_requested` included (the chain shows the gap); the wait itself stays listed |
| Every instance ends `complete`, `errored` or `terminated`, or is visibly gone after a move (W5) | held |

### Moves

An instance's state is in the workload's Durable Object storage on the
host that held the lease when it ran, and [that storage doesn't
move](locks.md). So when the workload moves (`tw deploy --replace
--force-takeover`, or a takeover of a failed host):

- **In-flight instances are gone from the new copy.** `get(id)` and
  `sendEvent` throw `instance.not_found`. None of them runs on the new
  host, and none acts on the old host after it is fenced
  (`e2e/dataplane:TestDataplaneWorkflows`, scenario `workflows-move`, W4).
  Create them again on the new copy if they must finish.
- **Their approvals leave the list.** `tw approve` lists a pending
  approval only from the host that holds its workload's lease now, so the
  old host's waits no longer show (decided ones stay in `--decided`).
- **A move back starts empty too.** If the workload later returns to a
  host it ran on before, that host discards its old copy of the
  workload's Durable Object storage before the workload starts, and the
  approvals that were still pending there go with it: the instances
  don't come back
  ([#565](https://github.com/rosskukulinski/tailworks/issues/565)).
- **`tw undeploy`, then a deploy again on the same host, keeps them.**
  The lease never went to another host, so the storage is the newest copy:
  instances, and their pending approvals, carry on
  ([#577](https://github.com/rosskukulinski/tailworks/issues/577)). While
  the workload is undeployed its pending approvals aren't listed.
  `tw undeploy --purge-storage` deletes the storage, and the pending
  approvals go with it
  ([#834](https://github.com/rosskukulinski/tailworks/issues/834)).
- Not supported: `script_name` (another Worker's Workflow; call that
  workload over the tailnet) and `schedules` (use `triggers.crons` and
  create the instance in `scheduled()`). Both are refused at deploy.

## Waiting for an approval

Any wait for an event of type `approval` or `approval-*` is an approval.
The Agents SDK's `waitForApproval` uses type `approval`:

```ts
export class RefundWorkflow extends AgentWorkflow<RefundAgent, { order: string; amount: number }> {
  async run(event, step) {
    const approval = await this.waitForApproval(step, { timeout: "7 days" });
    // approval.approver = { user, node, nodeId, tags, via }: who decided, from WireGuard
    // approval.comment  = what they wrote
    await step.do("refund", async () => { /* ... */ });
  }
}
```

With plain `step.waitForEvent("ok?", { type: "approval" })`, the event's
`payload` is `{ approved, approver, comment, reason?, metadata, decidedAt }`.

When the wait starts, tailworks lists it (`tw approve`, the admin UI,
`GET /_tw/approvals`) and records `approval_requested` in the audit log.

**Only tailworks delivers an approval.** App code cannot send an event of type
`approval` or `approval-*` (the Agents SDK's `approveWorkflow()` and
`rejectWorkflow()` throw `approval_requires_identity`), and tailworks removes any
`approver` field from events the app does send. So a Workflow can trust
`approver`: it is always tailworks', never something a request or the app's own
code made up.

**Timeouts reject.** When a wait times out (the default timeout is 24 hours;
set your own), nothing was approved: `waitForEvent` throws, the instance
errors unless you catch it, and tailworks records `approval_timeout`. To escalate,
catch the timeout and wait again (for example for `approval-manager`), or
notify someone from a step.

## Deciding

Three ways, all with the decider's own tailnet identity:

| From | How | Identity and grant checked |
|---|---|---|
| your app's own page on the workload's (or an object's) node | `POST /_tw/approvals/<workflow>/<instance>`, JSON `{"decision": "approve" \| "reject", "comment": "…"}`; `GET /_tw/approvals` lists what you may decide | the request's WireGuard caller; its `github.com/rosskukulinski/tailworks/cap/approve` grants toward that node |
| a terminal on a `tw link`ed machine | `tw approve [workload]` lists, `tw approve <workload> <instance> [--reject] [--comment …]` decides | mgmt's WhoIs of your machine; your `github.com/rosskukulinski/tailworks/cap/approve` grants toward `tag:tw-mgmt` |
| the admin UI | **approvals** page, Approve / Reject | the same as `tw approve` |

`/_tw/approvals` is answered by tailworks, never by your code. A `POST` must be
`Content-Type: application/json`: another website can't send that from a
browser on your tailnet without a CORS preflight, which tailworks never grants.
Public (Funnel) requests are always refused. A same-origin `fetch()` from a
page your Worker serves works (see the template).

On the tailworks host itself (the operator console, the local socket) there is no
personal identity, so `tw approve` is refused there (`no_identity`).
Being a tailworks admin does not let anyone approve: the grant does.

## Who may decide: grants

`github.com/rosskukulinski/tailworks/cap/approve` is an app capability, granted like any other. Each
grant value may narrow it; a missing field does not narrow, and `"*"` in a
list matches anything:

| field | narrows to |
|---|---|
| `workloads` | these workloads |
| `workflows` | these Workflow names |
| `steps` | these wait step names (`wait-for-approval` for `waitForApproval`) |
| `decisions` | `"approve"`, `"reject"` |
| `limits` | `{"<param>": <max>}`: the instance's numeric param must be ≤ max. An instance without that param does not match |

Grants are a union: any one matching grant allows the decision. For
example, anyone in support may approve refunds up to 100, finance any
amount, and the on-call bot may only reject:

```jsonc
"grants": [
  // the app's page and /_tw/approvals on the workload's node
  {"src": ["group:support"], "dst": ["tag:tw-wl-refunds"], "ip": ["tcp:80"],
   "app": {"github.com/rosskukulinski/tailworks/cap/approve": [{"workflows": ["refund"], "limits": {"amount": 100}}]}},
  {"src": ["group:finance"], "dst": ["tag:tw-wl-refunds"], "ip": ["tcp:80"],
   "app": {"github.com/rosskukulinski/tailworks/cap/approve": [{"workflows": ["refund"]}]}},
  // tw approve and the admin UI (through mgmt)
  {"src": ["group:finance"], "dst": ["tag:tw-mgmt"], "ip": ["tcp:443", "tcp:80"],
   "app": {"github.com/rosskukulinski/tailworks/cap/approve": [{"workloads": ["refunds"], "workflows": ["refund"]}]}},
  {"src": ["tag:oncall-bot"], "dst": ["tag:tw-wl-refunds"], "ip": ["tcp:80"],
   "app": {"github.com/rosskukulinski/tailworks/cap/approve": [{"decisions": ["reject"]}]}},
],
```

A refused decision is `403 cap_missing`, naming what was missing and the
grant to add (`snippet`); the instance keeps waiting. So is
`GET /_tw/approvals` from someone with no grant toward the node at all,
which is what the app's page shows first. The `snippet` is a complete
grant with your own identity as `src` and the real `dst`: the node's tags
(and `tcp:443` when the app has `tailnet.https`) for a decision on the
app's page, or `tag:tw-mgmt` for `tw approve` and the admin UI. If others
should approve too, put a group in `src` instead.

`tw deploy` warns when an app has Workflows but no approve grant covers
them yet: none whose `dst` reaches the workload's tags or `tag:tw-mgmt`
and whose values allow the app and Workflow. It prints the grant to paste
with `src` left as `"<who approves>"`, and `--json` lists the warning in
`warnings`. It's a warning, not a failure: "no approver yet" is a valid
state. There's no warning when mgmt can't read the policy. `tw policy`
prints both grants above for an app with Workflows, as an optional
section; `tw policy --apply` never writes them.

An approval is decided once. The first decision tailworks accepts is the
one delivered; any other, including one sent at the same moment by
another approver, gets `409 approval_not_pending`
(`hostd:TestDecideApprovalOnce`).

A decision for a workload with no running instance on its host gets
`503 upstream_unavailable`, and the approval stays pending; send it again
once `tw ls` shows the workload running. `tw approve` and the admin UI
show only the host answers mgmt passes on: `cap_missing`, `no_identity`,
`approval_not_pending`, `upstream_unavailable`, `bad_request` (the
instance waits for several approvals and the decision names no
`--step`) and `not_found`. Any other answer from the host is
`502 host_unavailable`, naming the host's status and code but not its
text (`mgmt:TestDecideApprovalHostCodes`).

The host delivers a decision to the Workflow through tailworks' runtime
inside the workload (for a microVM, inside the guest), and treats its
answer as the workload's: the runtime doesn't pick the code a decision
gets either, on the app's page (`/_tw/approvals`) or through mgmt. When
it doesn't take the decision, its `unknown_object` (no such Workflow
instance), `bad_request` (the Workflow engine refused the event) or
`upstream_unavailable` is passed on with its message. Any other answer
is `503 upstream_unavailable` naming the runtime's status and code but
not its text, and the host's log keeps what it said
(`hostd:TestApprovalDeliveryCodes`). The approval stays pending.

The Workflow can add its own rules on top, on tailworks' verified identity. The
template refuses an approval by the person who asked for the refund:

```ts
if (approval.approver.nodeId === event.payload.requester) {
  throw new NonRetryableError("the person who asked for a refund cannot approve it");
}
```

## Audit

Every step is a record on the host's audit chain (`tw audit`, the admin
UI):

| kind | when | detail |
|---|---|---|
| `approval_requested` | the wait starts | workload, workflow, instance, step, the instance's numeric params |
| `approval_decision` | an approval or rejection is delivered | the above, `decision`, `comment`, `approver` (user, node, nodeId, tags, via) |
| `approval_denied` | a decision is refused (`cap_missing`) | the above, `decision`, `code`, `approver` |
| `approval_timeout` | the wait timed out (rejected) | the above |

`approval_requested` and `approval_timeout` are reported by tailworks' runtime
inside the workload (the instance is checked to exist); decisions and
refusals are made and recorded by hostd itself.

## Noticing a waiting approval

`tw approve` (or `tw approve <workload>`) with no instance lists what is
waiting, oldest first, with its age and params, and `--decided` adds the
decided and timed-out ones the hosts still keep. (`tw approvals` still
works as a hidden alias that only lists.) The admin UI's approvals page
shows the same. Neither needs a tenant ID: both default to the tenants on your own tailnet, which
`GET /v1/whoami` reports (`tenants`, with your `approveGrants`). Pass
`--tenant` (or open `/ui/approvals?tenant=<tenant ID>`) only when your
tailnet has several.

### Notifications: a webhook per tenant

A tailworks admin can have mgmt tell people as soon as a Workflow starts
waiting ([ADR-047](design/adr/047-approval-notifications.md)):

```sh
tw notify set --webhook -        # paste the URL: it is a secret, shown again only as its origin
tw notify test                   # send a test event now
tw notify                        # show (origin, header names, events)
tw notify rm
```

mgmt then POSTs JSON to the URL for every `approval_requested`, usually
within seconds of the wait starting:

```json
{"event": "approval_requested", "tenantID": "tn_…", "workload": "refunds", "workflow": "refund",
 "instance": "…", "step": "wait-for-approval", "facts": {"amount": 120},
 "link": "https://tw-mgmt.<tailnet>.ts.net/ui/approvals?tenant=tn_…#<instance>",
 "cli": "tw approve refunds <instance> --workflow refund",
 "text": "Approval needed: refunds/refund instance … (amount=120). Decide: https://…",
 "sentAt": "2026-11-15T10:00:00Z"}
```

- **Slack, Mattermost, Google Chat:** an incoming-webhook URL works as is;
  they show `text`, and the link opens the request's row in the admin UI.
  Opening the link grants nothing: the approver still decides as their own
  tailnet identity, with their own grant.
- **Your own notifier** (email, paging, routing per app): point the
  webhook at it and read the JSON. A tailnet name (`http://notifier/hook`,
  a `*.ts.net` name, or a name under the tailnet's MagicDNS suffix on
  another control server) or a `100.x` address is dialed through mgmt's
  tailnet node only, and must resolve to another tailnet node: never
  mgmt's own, and not the mgmt machine's own Tailscale address unless the
  operator allows it (below). Anything else goes over the tailworks host's
  network, where by default only public addresses are reached: loopback,
  private (RFC 1918, ULA), link-local, CGNAT and the mgmt machine's own
  addresses are refused before any connection, so a tenant can't use mgmt
  to probe the operator's network (`tw notify test` then says `refused by
  policy`). A notifier on the operator's LAN, or on the mgmt machine,
  needs the operator's say-so: `tw up --webhook-allow 192.168.1.0/24`
  (or `127.0.0.1`; tw-mgmt `-webhook-allow`; CIDRs or addresses,
  comma-separated, saved in tw.json), and the webhook names it by IP or
  by a dotted name (`http://notifier.lan/hook`; a one-label name is
  looked up as a tailnet name). mgmt's own node is never a target.
  Redirects are never followed. Add a credential with `--header
  authorization` (read from stdin, never shown again).
- `tw notify test` reports the outcome: delivered (with the HTTP status),
  `refused by policy` for a destination the policy refuses (one message,
  whatever the name resolved to; the address and the reason are in mgmt's
  log, for the operator), or how delivery failed (the connection, DNS or
  TLS error, or the webhook's HTTP status).
- Each request has the header `Tw-Event: approval_requested`. Delivery is
  tried 3 times; a final failure is in the audit log
  (`notification_failed`), and the approval stays listed.

### Notifying from the Workflow itself

To notify per app, or someone specific, do it from a step before you wait:
a `fetch()` to a notifier on your tailnet (Workers reach tailnet peers
only). The approvals page link works from there too:

```ts
await step.do("notify", () => fetch("http://chat-bot/notify", {
  method: "POST",
  body: JSON.stringify({
    text: `Refund of ${event.payload.amount} needs approval`,
    link: `https://tw-mgmt.<tailnet>.ts.net/ui/approvals#${encodeURIComponent(event.instanceId)}`,
  }),
}));
const approval = await this.waitForApproval(step, { timeout: "2 days" });
```

For email, have the notifier (or a mail service's HTTP API reachable as a
tailnet peer) send it; Workers on tailworks don't reach the public internet.
