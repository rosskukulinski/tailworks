# ai-agent-mcp-binding (issue #714, part 2)

The `ai-agent` template calls its MCP server through a service binding to
the workload `mcp` (`env.MCP`, wrapped so a tailworks refusal throws a typed
error, then `mcpFetch` for the trace ID). `MCP_URL` stays as an optional
override (empty by default). README step 1, step 4, the troubleshooting
paragraph, "Under tw dev" and "What to change" updated; `tw types` rerun
(`MCP: Fetcher`).

Part 1 of #714 (a stable `tw-<workload>` entry node name) is a separate
branch, `stable-workload-name`; this part doesn't depend on it.

## Tests

- `go test ./cmd/tw -run TestTemplateTests/ai-agent`: pass (the template's
  `tw dev` test now expects `service_not_found`).
- `go test -tags sdk ./e2e/sdk -run TestVercelAI`: pass, including the new
  `TemplateDefaults` subtest, which deploys the template with no vars next
  to the `mcp` template and checks the tool calls and the agent's identity.
- `make templates-typecheck`: pass.
- `make changes-check`: ok.
