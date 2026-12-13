# triage-desk: an AI support agent with a person in the loop

A support inbox. An LLM agent triages each ticket, and a person on your
tailnet approves what it wants to do. The data is in D1, and the model is
reached through an LLM gateway on the tailnet, such as
[Aperture](https://tailscale.com/docs/aperture/what-is-aperture).

- **The agent** (`src/agent.ts`) runs a tool-use loop. It may look things up
  (`get_customer`, `search_help_center`, `find_similar_tickets`) and set the
  ticket's category and priority on its own. Anything a customer would
  notice is only *proposed*: `propose_reply`, `propose_refund` and
  `propose_escalation` each store a pending proposal.
- **The person** reads the agent's trace on the page and approves, edits or
  rejects each proposal. An approval carries the action out in one atomic D1
  batch: the reply is sent, the order refunded or the ticket assigned.
- **Identity comes from the tailnet.** There is no login: `getCaller(req)`
  is the verified caller, and each decision is recorded with its tailnet
  login. Tagged nodes (a webhook relay, CI) can file tickets but can't
  decide. Whoever filed a ticket can't approve its refund.
- **Guardrails are in code, not only in the prompt.** A refund above what's
  left on the order is refused when the agent proposes it (the model gets
  the error back and can correct itself) and again when a person approves it.
- **Generate** (`src/generate.ts`) has the model write new tickets about the
  real customers, orders and help-center topics, so the demo never runs dry.
  It forces one tool call (`tool_choice`) for structured output and checks
  each ticket before saving it.
- **The model** (`src/model.ts`) is a plain `fetch` to the gateway's
  `/v1/messages` (the Anthropic Messages API). It leaves from the Worker's
  own node, so the gateway knows the caller by its tag, and the app holds no
  API key. With `LLM_URL` empty, a scripted mock plays the agent: that is
  what `tw dev` and the tests use.

## Run it

```sh
tw init my-desk --template triage-desk && cd my-desk
tw dev                                   # http://127.0.0.1:8787, scripted model, in-memory D1
npm install && npm test                  # tw dev --env test, as two people and a tagged node
```

`npm install` is only for `npm test` and type-checking; `tw dev` and
`tw deploy` need nothing.

`tw dev` applies `migrations/` at start: the schema and demo data (customers,
orders, a help center and four tickets).

## Deploy it with a real model

1. Point the app at the gateway in `wrangler.jsonc`:

   ```jsonc
   "vars": {
     "LLM_URL": "http://<aperture-hostname>",
     "LLM_MODEL": "<a model it serves on /v1/messages>",
     "LLM_MODELS": "<more models to offer on the page, comma-separated>"
   }
   ```

   `curl http://<aperture-hostname>/v1/models` lists the models and the
   endpoints each one supports. Name Aperture in `tailworks.jsonc`
   `tailnet.connects` (by tag if it has one) so `tw deploy` checks the grant.

2. Deploy, then create the schema and demo data:

   ```sh
   tw deploy                             # shows the policy lines it needs, asks, writes them
   tw d1 migrations apply my-desk        # tw deploy doesn't apply migrations
   ```

3. The workload needs a grant to reach the gateway, and the gateway has to
   let its tag use the models. If a model's provider wants the client's own
   key, store it as a secret: the app sends it as `x-api-key`.

   ```sh
   tw secret put LLM_API_KEY             # reads the value from stdin
   ```

When the model can't be reached, the agent stops, the ticket goes back to
`new`, and the page shows the error: a tailworks code such as
`peer_not_visible` for a missing grant, or the gateway's own message.

## Files

| Path | What it is |
|---|---|
| `src/index.ts` | the API: tickets, running the agent, generating tickets, decisions on proposals |
| `src/agent.ts` | the agent loop, its tools and system prompt, the refund check |
| `src/generate.ts` | LLM-written demo tickets |
| `src/model.ts` | the gateway client (Anthropic Messages API) and the scripted mock |
| `migrations/` | the D1 schema and the demo data |
| `public/` | the page: inbox (open tickets first, done ones collapsed below), ticket view, proposals, agent trace |
| `test/app.test.js` | black-box tests under `tw dev` |

## API

| Request | Who | Answer |
|---|---|---|
| `GET /api/whoami` | anyone | `{login, node, tags, canDecide}` |
| `GET /api/config` | anyone | `{models, gateway}`: the models the page offers, default first |
| `GET /api/tickets` | anyone | the inbox, with each ticket's count of pending proposals |
| `POST /api/tickets` `{customer_id, subject, body}` | anyone | `201`, the ticket's detail |
| `POST /api/tickets/generate` `{count?, model?}` | anyone | the model writes 1 to 5 tickets (default 3); `201 {created, model}` |
| `GET /api/tickets/<id>` | anyone | ticket, customer, orders, the latest run's steps, proposals, sent messages |
| `POST /api/tickets/<id>/triage` `{model?}` | anyone | runs the agent; `409` while a run is in progress, `502` with the error if the model failed |
| `POST /api/proposals/<id>` `{decision: "approve"\|"reject", payload?}` | people only | the ticket's detail; `payload` edits the reply, the refund amount or the escalation note |
