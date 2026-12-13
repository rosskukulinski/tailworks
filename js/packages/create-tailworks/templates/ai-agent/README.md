# ai-agent

A Vercel AI SDK `ToolLoopAgent` whose tools are a tailworks MCP server's tools,
called over the tailnet. The loop runs in a Durable Object, one per caller,
so each agent is its own tailnet node, and the MCP server authorizes (and
audits) that agent, not the whole app. The reply streams as an AI SDK UI
message stream (what `useChat` reads).

**This is a two-workload demo.** The agent's tools live in a second app made
from the `mcp` template, and a grant in your tailnet policy says which of
those tools the agent may call. On its own (and under `tw dev`, which runs
one app) the agent's only reply is the typed refusal `service_not_found`.

The model is a **scripted mock** (`src/model.ts`), so the template runs with
no provider and no keys. It **ignores the prompt**: every request calls
`whoami`, `lookup_order {"order":"o1"}` and `refund {"order":"o1","usd":10}`,
then replies with the three results. The grant decides which calls succeed.

## Run it

You need a running tailworks (`tw up` or `tw link`) and access to your
tailnet policy (admin console › Access controls). Both apps go in sibling
directories.

**1. Deploy the MCP server as workload `mcp`.** The name matters: the
agent reaches it through a service binding to the workload `mcp`
(`wrangler.jsonc` `services`), and its `tailnet.connects` is
`tag:tw-wl-mcp`. Deploy both apps with the same tailworks login (one
tenant): a service binding names a workload of its own tenant.

The `mcp` template also gives the server a Tailscale Service, `svc:mcp`
(`"service": true`), so other apps can call it at `http://mcp/`. That needs
the `autoApprovers.services` entry `tw policy` prints (or writes with
`--apply`) and an OAuth client with Services › Write. Without them the
deploy fails and says so; to go without a Service, set
`"tailnet": { "service": false }` in the server's `tailworks.jsonc`. On
Headscale, which has no Services, `tw init` leaves the line out.

```sh
tw init mcp --template mcp
cd mcp
tw policy          # paste what it prints into your tailnet policy (or: tw policy --apply)
tw deploy
cd ..
```

**2. Scaffold the agent.**

```sh
tw init ai-agent --template ai-agent
cd ai-agent
```

`tw init` names the tags after the app: `tag:tw-wl-ai-agent` for the Worker
and `tag:tw-ai-agent-ai-agent` for each agent (a different directory name
gives different tags; `tailworks.jsonc` has yours).

**3. Grant the agent its tools.** Add this to the `"grants"` list of your
tailnet policy. It is also the comment at the bottom of your
`tailworks.jsonc`, with your tags filled in.

```jsonc
{ "src": ["tag:tw-ai-agent-ai-agent", "tag:tw-wl-ai-agent"], "dst": ["tag:tw-wl-mcp"], "ip": ["tcp:80"],
  "app": { "example.com/cap/mcp": [{ "tools": ["lookup_order"] }] } }
```

`tw policy` writes the rest the agent needs (its tagOwners and a plain
`tcp:80` grant to `tag:tw-wl-mcp`), but not this capability: tailworks
doesn't know which tools you want the agent to have. Without it, `whoami`
still works and both other tools fail with `cap_missing`.

The grant names `tag:tw-wl-mcp`, not `svc:mcp`: the service binding dials
the `mcp` workload's own node, and a capability reaches the server only on
a grant to the address the caller dialed
([services.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/services.md)).

**4. Deploy and call it.**

```sh
tw policy          # paste what it prints (or: tw policy --apply)
tw deploy          # prints the workload's URL: http://tw-ai-agent….ts.net/
curl -N '<that URL>'
```

No `--var` is needed: `env.MCP` finds the `mcp` workload wherever it runs,
whatever its node is called. You can call the agent only if a grant lets
you reach `tag:tw-wl-ai-agent` on port 80; `tw policy` prints one for
everyone on your tailnet.

### What a working reply looks like

The body is an SSE stream (`data: {…}` lines, ending `data: [DONE]`): a
`tool-input-available` and a `tool-output-available` event per tool call,
then `text-delta` events whose text joins to (JSON shortened here):

```text
Tool results:
whoami: [{"type":"text","text":"{\"nodeId\":\"…\",\"node\":\"tw-ai-agent-aiagent-….ts.net\",\"tags\":[\"tag:tw-ai-agent-ai-agent\"]}"}]
lookup_order: [{"type":"text","text":"{\"order\":\"o1\",\"total\":42,\"status\":\"shipped\"}"}]
refund: [{"type":"text","text":"{\"code\":\"cap_missing\",\"message\":\"tool \\\"refund\\\" not granted to …\",…}"}]
```

- `whoami` shows the MCP server saw the agent's own node, not the workload.
- `lookup_order` succeeded because the grant lists it.
- `refund` was refused because the grant doesn't. Add `"refund"` (and
  `"limits": {"refund": {"maxUsd": 50, "perDayUsd": 200}}`) to the grant
  and every request refunds $10, until `perDayUsd` is spent.

A `404` with `tw-error: service_not_found` means no workload `mcp` is
deployed in your tenant. A `403` with `tw-error: peer_not_visible` or
`acl_denied` means the `tcp:80` grant to `tag:tw-wl-mcp` is missing.
`cap_missing` in every tool's result means the capability grant in step 3
is missing.

### Routes

`GET /?prompt=…` is your own agent, `/agents/<name>?prompt=…` a named one,
and `/worker?prompt=…` runs the same loop in the Worker, with the
workload's identity (that is why the grant includes `tag:tw-wl-ai-agent`).
The scripted model ignores `prompt`; a real model reads it.

### Under `tw dev`

`tw dev` runs one app on its own local control plane, so there is no MCP
server to reach: every request returns `service_not_found`, which is what
`test/app.test.js` checks. Use it to work on the agent code; try the tools
with a deployment.

`npm install` is only for `npm test` and type-checking; `tw dev` and
`tw deploy` need nothing.

## What to change

- `src/model.ts`: swap the mock for a real model. Point an
  OpenAI-compatible provider at an LLM gateway on your tailnet, and pass
  `fetch: ctx.tailnet.fetch` so requests leave from the agent's node
  (the file has the code). Keep any API key in a secret
  (`tw secret put LLM_API_KEY`), not in `vars`.
- `wrangler.jsonc` `services`: the MCP server's workload name, if it isn't
  `mcp`.
- `wrangler.jsonc` `vars.MCP_URL`: set it to call an MCP server by URL,
  for example through the `mcp` workload's Service, `http://mcp/mcp` (a bare
  name matches the first label of a node or Service in the agent's
  netmap), or one that isn't a workload of your tenant. The call still
  leaves from the agent's node. Through the Service, the grant in step 3
  must name `svc:mcp` instead of `tag:tw-wl-mcp`. `tw deploy --var
  MCP_URL=…` sets it for one deploy.
- `tailworks.jsonc` `tailnet.connects`: the MCP server's tag, so `tw deploy`
  checks the `tcp:80` grant. The capability in the grant (step 3) carries
  which tools the agent may call.

More: [recipes.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/recipes.md#call-an-llm-through-a-gateway-on-your-tailnet).
