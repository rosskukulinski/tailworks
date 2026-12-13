# @tailworks/tailnet

The tailnet side of a [tailworks](https://github.com/rosskukulinski/tailworks)
Worker or Durable Object: who is calling (verified over WireGuard), and
egress from the workload's or the object's own tailnet node.

It is a library for apps that tailworks runs: running one needs the `tw`
CLI, on macOS 14+ on Apple silicon or Linux arm64/amd64 (see
[docs/INSTALL.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/INSTALL.md)). `tw init` scaffolds an app that already depends
on it.

```ts
import { getCaller, tailnet, isTailnetError } from "@tailworks/tailnet";

export default {
  async fetch(req: Request, env: Env, ctx: ExecutionContext) {
    const who = getCaller(req); // nodeId, node, tags, user, caps()
    return Response.json({ hello: who.node });
  },
};
```

- `getCaller(req)`, `getRequester(req)`, `principalKey(caller)`: the
  verified caller of a request.
- `tailnet(ctx)`: `ctx.tailnet` (`fetch`, `spawn`, `kill`, `self`,
  `audit`), or a typed `no_identity` error off tailworks.
- `TailnetError`, `isTailnetError`, `fromResponse`: tailworks' typed errors
  and their catalog.
- `@tailworks/tailnet/mcp`: stateless MCP servers authorized per caller
  from the tailnet (no OAuth and no sessions: WireGuard and WhoIs
  authenticate every request). Needs `nodejs_compat`.

  ```ts
  import { withTailnet, caller, authorizeTool, budget } from "@tailworks/tailnet/mcp";
  export { TwBudget } from "@tailworks/tailnet/mcp/budget-do";
  ```

  - `withTailnet(handler)`: wraps an MCP handler (for example
    `createMcpHandler` from `agents/mcp/server`) so `caller()` works inside
    tools.
  - `authorizeTool(caller, cap, facts)`: checks the caller's app capability
    grant (tool name, limits such as `maxUsd`) and throws `cap_missing`.
  - `budget(ns, caller, tool).reserve(n)`: a per-caller daily budget kept in
    the `TwBudget` Durable Object.
  - `mcpFetch(ctx)`: a `fetch` for MCP clients that leaves from this node's
    tailnet identity.
  - `withTailnet(handler, { publicOAuth: { resource, authorizationServers, verify } })`:
    also serve public (Funnel) requests that carry an OAuth bearer token for
    `resource`, for hosted assistants such as claude.ai and ChatGPT. It
    serves the protected resource metadata and the `401` challenge; tools
    see the caller through `requester()` (`kind: "public"`, the token's
    `subject`), while `caller()` and `authorizeTool()` keep refusing public
    requests. `introspectionVerifier({ endpoint })` checks tokens with
    RFC 7662 (tsidp's `/introspect`). Recipe:
    [docs/mcp-public.md](https://github.com/rosskukulinski/tailworks/blob/master/docs/mcp-public.md).

  `tw init my-mcp --template mcp` creates a working server. These used to
  be the `@tailworks/mcp` package, which is retired: import from
  `@tailworks/tailnet/mcp` (and `@tailworks/tailnet/mcp/budget-do`) instead.
- `@tailworks/tailnet/testing`: `withCaller` and a fake `ctx.tailnet` for
  unit tests; `@tailworks/tailnet/testing/dev`: black-box tests against
  `tw dev`. `testing/dev` only drives the `tw dev` process, so it works for
  any runtime: that is why the Node-tier templates list `@tailworks/tailnet`
  as a devDependency.

Add `"@tailworks/tailnet"` to `compilerOptions.types` in `tsconfig.json`
(next to `@cloudflare/workers-types`) to type `ctx.tailnet`. Every `tw init`
template does this.

Docs: [testing](https://github.com/rosskukulinski/tailworks/blob/master/docs/testing.md),
[errors](https://github.com/rosskukulinski/tailworks/blob/master/docs/errors.md),
[wrangler compatibility](https://github.com/rosskukulinski/tailworks/blob/master/docs/wrangler.md).
