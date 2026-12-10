package cliflow

import (
	"bytes"
	"os"
)

// NoService turns off the mcp template's Tailscale Service ("service": true,
// #750) in its tailworks.jsonc: the scenario calls the MCP server at its
// workload node, and a Service would need the Services scope and an
// autoApprovers entry on every tailnet the scenario runs against.
func NoService(b []byte) []byte {
	return bytes.Replace(b, []byte(`"service": true`), []byte(`"service": false`), 1)
}

// noServiceFile applies NoService to the tailworks.jsonc at path.
func noServiceFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return os.WriteFile(path, NoService(b), 0o644)
}
