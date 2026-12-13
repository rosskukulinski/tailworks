---
kind: breaking
upgrade: []
---
`@tailworks/mcp` is retired and no longer published (issue #536). It has
been a re-export of `@tailworks/tailnet/mcp` since v0.7. To migrate, change
`@tailworks/mcp` to `@tailworks/tailnet/mcp` and `@tailworks/mcp/budget-do`
to `@tailworks/tailnet/mcp/budget-do`, then drop `@tailworks/mcp` from
`package.json`. The API, the `TwBudget` class name and its Durable Object
storage are unchanged. `tw deploy` and `tw dev` print this rename when a
build can't resolve `@tailworks/mcp`.
