# create-tailworks

Create a [tailworks](https://github.com/rosskukulinski/tailworks) app from a
template:

```sh
npm create tailworks@latest my-app -- --template hello
cd my-app && npx tailworks dev      # run it locally, no tailnet needed
npx tailworks deploy                # or tw deploy: run it on your tailnet
npm install && npx tsc --noEmit     # only for type-checking and npm test
```

Running an app needs the `tw` CLI (the `tailworks` npm package, or the
release tarball) on macOS 14+ on Apple silicon or Linux arm64/amd64; see
[docs/INSTALL.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/INSTALL.md).

With the `tw` CLI on your PATH this runs `tw init`; otherwise it copies
the template and renames it the way `tw init` does: the workload, the npm
package and the template's `tag:tw-…` tags are named after the directory
(or `--name`). `--tags` and `--object-tags` are passed to `tw init` and
need it. The templates are in
[`templates/`](https://github.com/rosskukulinski/tailworks/tree/master/js/packages/create-tailworks/templates):

- `hello`: a Worker that returns its verified caller and does a private fetch.
- `agent`: a Cloudflare Agents SDK `Agent` (state, `this.sql`, per-object node
  and egress, `routeAgentRequest` with WebSockets and `getCaller` in
  `onConnect`, `schedule()`, `ctx.tailnet.spawn` of a sub-agent).
- `mcp`: a stateless MCP server (`createMcpHandler` from `agents/mcp/server`)
  wrapped in `withTailnet`, with `authorizeTool`, a DO-backed `budget` and a
  `whoami` tool.
- `ai-agent`: a Vercel AI SDK `ToolLoopAgent` in a Durable Object (one agent,
  one node per caller) whose tools are a tailworks MCP server's tools over the
  tailnet (`@ai-sdk/mcp` + `@tailworks/tailnet/mcp` `mcpFetch`); it streams a UI message
  response. It ships with a scripted mock model (`src/model.ts`, no keys);
  swap in a real provider. Its tools need a second app, the `mcp` template
  deployed as workload `mcp`, and a grant; its README walks through both.
- `chat-agent`: Cloudflare's [chat agent example](https://developers.cloudflare.com/agents/examples/chat-agent/):
  an `AIChatAgent` (`@cloudflare/ai-chat`) and a chat page at `/`, with a
  server tool, a client tool the browser answers, and a tool that asks for
  approval. One chat per caller, each its own node. The model is
  [Aperture](https://tailscale.com/docs/aperture/what-is-aperture) (or any
  OpenAI-compatible gateway on your tailnet) when `vars.LLM_URL` is set,
  else a scripted mock.
- `pi-agent`: Cloudflare's [Pi harness](https://developers.cloudflare.com/agents/harnesses/pi/)
  (`PiHarness` from `agents/harness/pi`): Pi Durable in a Durable Object,
  its transcript, tool calls and recovery in the object's SQLite, with a
  `word_count` tool. One assistant per caller. The model is Aperture (or
  any OpenAI-compatible gateway) when `vars.LLM_URL` is set, else a
  scripted mock.
- `triage-desk`: a support inbox where an LLM agent triages tickets with
  tools and only *proposes* replies, refunds and escalations, and a person
  on the tailnet approves, edits or rejects each one (recorded by tailnet
  identity). Tickets, the agent's trace and the proposals are in D1. The
  model is Aperture (or any gateway that speaks the Anthropic Messages API)
  when `vars.LLM_URL` is set, else a scripted mock.
- `lock`: a lease-based lock and leader-election service: one Durable
  Object per lock name, holders recorded by tailnet identity, fencing tokens
  that keep increasing across a move to another host, and a copyable client
  (`src/client.ts`: `acquire`, `renew`, `release`, `withLock`). See
  [docs/locks.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/locks.md).
- `static-site`: wrangler `assets`: the files in `public/` served next to a
  Worker that answers `/api/*` and checks the caller (`getCaller`) before it
  serves `/team/`. No build step. See
  [docs/wrangler.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/wrangler.md#assets).
- `refund-approval`: a Cloudflare Workflow (`AgentWorkflow`) started by an
  Agent that waits for a person's approval (`waitForApproval`). Tailworks delivers
  the approval only from a tailnet identity holding `github.com/rosskukulinski/tailworks/cap/approve`
  (`tw approve`, the admin UI, or the page at `/`), and the Workflow sees
  who approved; it also refuses an approval by the requester. See
  [docs/approvals.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/approvals.md).
- `node-workflow`: the opt-in Node process tier
  ([docs/node-tier.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/node-tier.md)):
  a `node:http` server with a Vercel Workflow (`"use workflow"`) behind
  `@tailworks/node`. Needs Node.js and `npm install` on the deploying machine; it is
  not deployable offline from the release.
- `python`: a Python Worker (Pyodide, as on Cloudflare) with a Python
  Durable Object; it answers with its verified caller. See
  [docs/python.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/python.md).

The verified SDK surface and its gaps are in
[docs/COMPAT.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/COMPAT.md).

Each template has a `tsconfig.json` (`@cloudflare/workers-types` plus
`@tailworks/tailnet`) and a `worker-configuration.d.ts` with the global
`Env` that `tw types` generates from `wrangler.jsonc` and `tailworks.jsonc`.
Run `tw types` again after you change either.

`create-tailworks build [dir]` and `create-tailworks build-node [dir]` are
the bundlers `tw deploy` uses.
