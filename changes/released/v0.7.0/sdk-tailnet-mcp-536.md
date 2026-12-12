---
kind: feature
upgrade: []
---
The MCP helpers moved into the Workers SDK: import `withTailnet`,
`caller`, `requester`, `authorizeTool`, `budget`, `mcpFetch` and
`introspectionVerifier` from `@tailworks/tailnet/mcp`, and `TwBudget` from
`@tailworks/tailnet/mcp/budget-do` (issue #536). The `mcp` and `ai-agent`
templates now depend on `@tailworks/tailnet` only.

`@tailworks/mcp` is deprecated. It is now a re-export of
`@tailworks/tailnet/mcp`, kept for this release so existing apps build
unchanged, and will be retired in a later release. To migrate, change
`@tailworks/mcp` to `@tailworks/tailnet/mcp` and `@tailworks/mcp/budget-do`
to `@tailworks/tailnet/mcp/budget-do`, then drop `@tailworks/mcp` from
`package.json`. The API, the `TwBudget` class name and its Durable Object
storage are unchanged.
