# refund-approval

An Agents SDK agent starts a durable **Cloudflare Workflow** per refund,
and the Workflow waits for a person to approve it. On tailworks an approval is a
decision by a **tailnet identity**: tailworks checks the approver's
`github.com/rosskukulinski/tailworks/cap/approve` grant before the Workflow sees it, and app code
can't approve its own workflows. The Workflow adds its own rule: whoever
asked for the refund can't approve it.

## Run it

```sh
tw dev                                           # http://127.0.0.1:8787, no tailnet needed
curl -X POST 'http://127.0.0.1:8787/agents/refund-agent/alice/refund?order=o1&amount=42'
#   {"id":"wf_…","approve":"tw approve <app> wf_…"}
curl http://127.0.0.1:8787/agents/refund-agent/alice/refunds   # "waiting for approval"
```

`tw dev` has no policy, so it grants no one
`github.com/rosskukulinski/tailworks/cap/approve`: the refund waits, and
the approval page at `/` answers `cap_missing` with the grant to add.
Approve with a deployment:

```sh
tw deploy
curl -X POST 'http://<workload node>/agents/refund-agent/alice/refund?order=o1&amount=42'
tw approve                                       # what's waiting
tw approve <app> <instance>                      # as someone with the grant; <app> is the workload name
curl http://<workload node>/agents/refund-agent/alice/refunds
```

`npm install` is only for `npm test` and type-checking; `tw dev` and
`tw deploy` need nothing.

Until your policy has a `github.com/rosskukulinski/tailworks/cap/approve`
grant for this app, `tw deploy` warns that no one can approve its
Workflows yet and prints a grant to paste, with `src` left for you to fill
in. `tw policy` shows both approver grants (for the app's page and for
`tw approve`). The deploy still succeeds: who may approve is your call.

Approvers can also open the workload's page (`/`) in a browser on the
tailnet, or use the admin console.

## What to change

- `src/index.ts` `RefundWorkflow.run`: your steps (`step.do`), the
  approval timeout (7 days here; nothing is refunded when it runs out) and
  your own rules on `approval.approver`.
- The policy: who may approve what. A grant of `github.com/rosskukulinski/tailworks/cap/approve` to
  this workload's tag, with limits on the Workflow's params, e.g. support
  up to 100 and finance any amount.
- `wrangler.jsonc` `workflows`: the Workflow (`refund`); with more than
  one, pick it with `tw approve … --workflow <name>`.

More: [approvals.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/approvals.md).
