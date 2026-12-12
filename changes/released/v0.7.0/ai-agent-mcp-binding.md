---
kind: fix
upgrade: []
---
The `ai-agent` template reaches its MCP server through a service binding
(`services: [{ "binding": "MCP", "service": "mcp" }]`) instead of the URL
`http://tw-mcp/mcp`, which never resolved: the `mcp` workload's node is not
named `tw-mcp`. Following the template's README now works with no `--var`.
`MCP_URL` is still there, empty by default, for an MCP server that isn't a
workload of your tenant. Under `tw dev` the agent now answers
`service_not_found` (there is no `mcp` workload) instead of
`peer_not_visible`. Apps made from the template before this release keep
their `MCP_URL` and need `--var MCP_URL=http://<mcp node from tw ls>/mcp`,
or the same `services` entry and code change.
