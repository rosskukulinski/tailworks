# @tailworks/mcp (deprecated)

This package moved into
[`@tailworks/tailnet`](https://github.com/rosskukulinski/tailworks/tree/master/js/packages/tailnet)
as the `mcp` subpath. `@tailworks/mcp` is now a re-export of it, kept for one
release, then retired. Change your imports:

```diff
-import { withTailnet, caller, authorizeTool, budget } from "@tailworks/mcp";
-export { TwBudget } from "@tailworks/mcp/budget-do";
+import { withTailnet, caller, authorizeTool, budget } from "@tailworks/tailnet/mcp";
+export { TwBudget } from "@tailworks/tailnet/mcp/budget-do";
```

and drop `@tailworks/mcp` from your `package.json`. The API, the `TwBudget`
class name and its storage are unchanged.
