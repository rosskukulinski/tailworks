# mcp

A stateless MCP server (streamable HTTP, `createMcpHandler`) whose tools
are authorized **per caller by a tailnet grant**. There is no OAuth and no
session: WireGuard identifies every request, and the caller's app
capability says which tools it may call and with what limits.

Tools: `whoami`, `lookup_order`, `refund` (checks `maxUsd` per call and
`perDayUsd` per caller, kept in a Durable Object, `TwBudget`).

## Run it

```sh
tw dev                 # serves MCP on http://127.0.0.1:8787/mcp (its / answers 404)
tw dev --once          # smoke test: sends an MCP initialize to /mcp
tw deploy
```

`npm install` is only for `npm test` and type-checking; `tw dev` and
`tw deploy` need nothing.

The template hosts a Tailscale Service, `svc:<app>` (`tailworks.jsonc`
`"service": true`), so the server keeps one name and address across
redeploys and host moves. Connect a client to `http://<app>/mcp` (the
Service) or `http://<workload node>/mcp`; an MCP client in another
tailworks app calls it over the tailnet (the `agent` and `ai-agent` templates
do). The Service needs the `autoApprovers.services` entry `tw policy`
prints (`tw policy --apply` writes it) and an OAuth client with Services ›
Write; `"service": false` turns it off. Headscale has no Services, so
there `tw init` leaves the line out. To use it from claude.ai or ChatGPT, which need a public URL with
OAuth, see
[mcp-public.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/mcp-public.md).

## What to change

- `src/index.ts`: register your tools. Call
  `authorizeTool(caller(), cap, {tool, …})` at the top of each one, and
  `budget(…).reserve(n)` for anything with a running total.
- The tailnet policy decides who gets which tools. A grant to the
  Service carries the app capability for callers that dial
  `http://<app>/`. Here the callers are the `SupportAgent`s of an app made
  with `tw init agent --template agent`:

  ```jsonc
  {"src": ["tag:tw-agent-support-agent"], "dst": ["svc:<app>"], "ip": ["tcp:80"],
   "app": {"example.com/cap/mcp": [{"tools": ["lookup_order", "refund"],
           "limits": {"refund": {"maxUsd": 50, "perDayUsd": 200}}}]}}
  ```

  A capability follows the address the caller dialed: callers that dial
  the workload node (a service binding does, as in `ai-agent`) need it on a
  grant to `tag:tw-wl-<app>` instead.
- `wrangler.jsonc` `vars.MCP_CAP`: the capability name, if you'd rather not
  use `example.com/cap/mcp`.

More: [agents.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/agents.md)
and [COMPAT.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/COMPAT.md#mcp).
