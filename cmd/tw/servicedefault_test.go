package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/mgmt"
)

// tw deploy's note and preflight fix for a defaulted Service (#750).
func TestServiceDefaultCLI(t *testing.T) {
	def := &mgmt.TwConfig{Replicas: 2}
	explicit := &mgmt.TwConfig{Replicas: 2}
	explicit.Tailnet.Service = []byte("true")
	if n := serviceDefaultNote(true, def); !strings.Contains(n, "default for replicas > 1") || !strings.Contains(n, "tailnet.service: false") {
		t.Fatalf("note %q", n)
	}
	if serviceDefaultNote(true, explicit) != "" || serviceDefaultNote(false, def) != "" {
		t.Fatal("note for an explicit Service, or without one")
	}
	pf := mgmt.PreflightResult{Service: "svc:web", ServiceUnapproved: true}
	if fix := strings.Join(serviceDefaultPreflightFix(def, pf, preflightFailure(pf)).Fix, "\n"); !strings.Contains(fix, `"service": false`) {
		t.Fatalf("fix %s", fix)
	}
	if fix := strings.Join(serviceDefaultPreflightFix(explicit, pf, preflightFailure(pf)).Fix, "\n"); strings.Contains(fix, `"service": false`) {
		t.Fatalf("explicit Service got the opt-out: %s", fix)
	}
}

// The mcp template's "service": true, and tw init leaving it out on
// Headscale (initservice.go).
func TestInitHeadscaleService(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "js", "packages", "create-tailworks", "templates", "mcp", "tailworks.jsonc"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := mgmt.ParseTwConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if name, _ := cfg.ServiceName("mcp"); name != "svc:mcp" {
		t.Fatalf("mcp template Service %q", name)
	}
	out, ok := initDropService(raw)
	if !ok {
		t.Fatal("initDropService left the mcp template's Service")
	}
	cfg, err = mgmt.ParseTwConfig(out)
	if err != nil {
		t.Fatalf("after initDropService: %v\n%s", err, out)
	}
	if name, _ := cfg.ServiceName("mcp"); name != "" || len(cfg.Tailnet.Tags) != 1 {
		t.Fatalf("after initDropService: service %q tags %v\n%s", name, cfg.Tailnet.Tags, out)
	}

	// Only on a Headscale state dir.
	for _, mode := range []string{"oauth", "headscale"} {
		sd, dir := t.TempDir(), t.TempDir()
		os.WriteFile(filepath.Join(sd, "tw.json"), []byte(`{"version": 1, "mintMode": "`+mode+`"}`), 0o600)
		os.WriteFile(filepath.Join(dir, "tailworks.jsonc"), raw, 0o644)
		got := initHeadscaleService(sd, dir)
		b, _ := os.ReadFile(filepath.Join(dir, "tailworks.jsonc"))
		if got != (mode == "headscale") || strings.Contains(string(b), `"service": true`) != (mode != "headscale") {
			t.Fatalf("%s: dropped %v\n%s", mode, got, b)
		}
	}
}
