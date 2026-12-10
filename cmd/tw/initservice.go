package main

import (
	"os"
	"path/filepath"
	"regexp"
)

// The mcp template asks for a Tailscale Service ("service": true), the
// template's default (#750). Headscale has no Services, and an explicit
// tailnet.service is refused there (profile_unsupported), so tw init on a
// Headscale tailworks leaves the line out: the app deploys as it would have
// before, reached at its own workload node's MagicDNS name.

// initServiceLineRE is a template's own `"service": true,` line.
var initServiceLineRE = regexp.MustCompile(`(?m)^[ \t]*"service"[ \t]*:[ \t]*true[ \t]*,[^\n]*\n`)

// initDropService removes the template's "service": true line from b.
func initDropService(b []byte) ([]byte, bool) {
	out := initServiceLineRE.ReplaceAll(b, nil)
	return out, len(out) != len(b)
}

// initHeadscaleService applies initDropService to dir's tailworks.jsonc when
// this tw runs the Headscale profile. It reports whether it did.
func initHeadscaleService(stateDir, dir string) bool {
	s, err := openState(stateDir)
	if err != nil || !s.Cfg.headscale() {
		return false
	}
	p := filepath.Join(dir, "tailworks.jsonc")
	b, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	nb, ok := initDropService(b)
	if !ok {
		return false
	}
	return os.WriteFile(p, nb, 0o644) == nil
}
