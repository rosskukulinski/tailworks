---
kind: fix
upgrade: []
---
Cloudflare Agents SDK 0.35.0 and later refuse `addMcpServer` to an IP
literal in a private range, and every tailnet IP is in `100.64.0.0/10`, so
an agent that names its MCP server as `http://100.x.y.z/mcp` now fails with
"Blocked URL … is a private or local address". Name the server instead:
its MagicDNS name, the first label of it, or a Tailscale Service name
(`http://mcp/mcp`). The SDK checks only the host string, and tailworks
resolves the name in the agent's netmap, so the SDK's protection for
public routes stays on. The templates still pin agents 0.34.0, and none
of them uses an IP literal. `docs/COMPAT.md` lists it.
