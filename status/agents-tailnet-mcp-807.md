# agents-tailnet-mcp-807

Issue #807: agents 0.35.0's `addMcpServer` refuses tailnet IP literals.

## Findings
- 0.35.0's MCP client checks every server URL (and each redirect hop)
  against `MCP_URL_POLICY = { allowLoopback: true }` in its `url-policy`
  module. The check is on the host **string** only: IP literals in private
  ranges (100.64.0.0/10 included), hosts whose last label is numeric,
  `localhost`, `*.localhost` and `*.internal`. No DNS resolution, and no
  opt-out for MCP (`allowPrivateHosts` exists only on the web tools).
- So a MagicDNS name, its first label, or a Service name passes the SDK
  check, and netd resolves it in the object's netmap. No shim, no pin.

## Changes
- `e2e/sdk/cfagents_test.go`: `AgentAsMCPClient` and `SameHostMCP` name the
  MCP server by MagicDNS name; new `MCPClientRefusesTailnetIP` pins the
  SDK's refusal of an IP literal so a change in the SDK shows up.
- `docs/COMPAT.md`: agents 0.35.0 pin, the IP-literal row and what to use.
- Templates (`agent`, `chat-agent`, `mcp`, `pi-agent`, `refund-approval`)
  pin agents 0.34.0 and use no IP-literal MCP URLs; `ai-agent` uses
  `@ai-sdk/mcp` and a service binding / `http://mcp/mcp`. Unchanged.

## Tests (at origin/master c2766171 + this branch)
- `make lint`: pass
- `make test`: pass (local; mbp unreachable)
- `make test-sdk`: pass (TestCloudflareAgents incl. AgentAsMCPClient,
  MCPClientRefusesTailnetIP, SameHostMCP)
- `make templates-typecheck`: pass
- `TW_COMPAT_ONLY='^ag-' make e2e-compat-dev`: pass (21 ag- projects)
