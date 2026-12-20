//go:build linux

package main

import (
	"slices"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/guest/proto"
)

// The heap cap is a share of the guest's RAM, put before the app's own
// arguments; HeapPercent 0 (the app sets its own) adds nothing.
func TestNodeArgv(t *testing.T) {
	nc := &proto.NodeConfig{Argv: []string{"--enable-source-maps", "dist/server.mjs"}, HeapPercent: 60}
	if got, want := nodeArgv(nc, 512*1024), []string{"--max-old-space-size=307", "--enable-source-maps", "dist/server.mjs"}; !slices.Equal(got, want) {
		t.Fatalf("512 MiB: %q, want %q", got, want)
	}
	if got := nodeArgv(nc, 4*1024); got[0] != "--max-old-space-size=16" {
		t.Fatalf("tiny guest: %q (want the 16 MiB floor)", got)
	}
	nc.HeapPercent = 0
	if got := nodeArgv(nc, 512*1024); !slices.Equal(got, nc.Argv) {
		t.Fatalf("no cap: %q", got)
	}
	if &nodeArgv(nc, 0)[0] == &nc.Argv[0] {
		t.Fatal("nodeArgv must copy the config's argv")
	}
}

func TestNodeBackoff(t *testing.T) {
	for n, want := range map[int]time.Duration{0: 250 * time.Millisecond, 1: 250 * time.Millisecond, 2: 500 * time.Millisecond,
		5: 4 * time.Second, 6: 8 * time.Second, 7: 10 * time.Second, 50: 10 * time.Second} {
		if got := nodeBackoff(n); got != want {
			t.Errorf("nodeBackoff(%d) = %v, want %v", n, got, want)
		}
	}
}
