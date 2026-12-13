//go:build linux

package procsb

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
)

// TestScanHostSocketsFindsVmhelper: the scan lists the root microVM
// helper's socket (issue #960) the way it lists tailscaled's: by its
// canonical path, with its mode, apart from the container-engine sockets
// (Hard), and only while it is a socket this user may connect to. Driven
// from a fixture root with a real listener; no root needed.
func TestScanHostSocketsFindsVmhelper(t *testing.T) {
	t.Parallel()
	if helperapi.DefaultSocket != vmhelperSocket {
		t.Fatalf("procsb scans %s, the helper listens on %s", vmhelperSocket, helperapi.DefaultSocket)
	}
	root := t.TempDir()
	if len(filepath.Join(root, vmhelperSocket)) > 100 {
		t.Skipf("unix socket paths are capped at 108 bytes: %s", root)
	}
	if hs := scanSockets(root); !hs.Empty() {
		t.Fatalf("empty root: %+v", hs)
	}

	sock := listenAt(t, root, vmhelperSocket)
	if err := os.Chmod(sock, 0o666); err != nil { // what tw-vmhelper sets
		t.Fatal(err)
	}
	hs := scanSockets(root)
	if hs.VMHelper != vmhelperSocket || hs.VMHelperMode.Perm() != 0o666 {
		t.Fatalf("VMHelper = %q mode %v, want %s mode 0666: %+v", hs.VMHelper, hs.VMHelperMode, vmhelperSocket, hs)
	}
	if hs.Tailscaled != "" || len(hs.Hard) != 0 || hs.Empty() {
		t.Fatalf("the helper's socket is neither tailscaled's nor a container engine's: %+v", hs)
	}
	if d := hs.ViaUnix(); !strings.Contains(d, vmhelperSocket) || !strings.Contains(d, "root microVM helper") || !strings.Contains(d, "mode 0666") {
		t.Fatalf("ViaUnix = %q", d)
	}

	// Next to tailscaled's socket both are named, tailscaled's first.
	listenAt(t, root, "/run/tailscale/tailscaled.sock")
	hs = scanSockets(root)
	if hs.Tailscaled != "/run/tailscale/tailscaled.sock" || hs.VMHelper != vmhelperSocket || len(hs.Hard) != 0 {
		t.Fatalf("with tailscaled's socket: %+v", hs)
	}
	if d := hs.ViaUnix(); !strings.Contains(d, "/run/tailscale/tailscaled.sock (the host's tailnet identity) and "+vmhelperSocket) {
		t.Fatalf("ViaUnix = %q", d)
	}

	// Not connectable (no write permission; root always has it), then not
	// a socket at all: not listed.
	if os.Getuid() != 0 {
		if err := os.Chmod(sock, 0o444); err != nil {
			t.Fatal(err)
		}
		if hs := scanSockets(root); hs.VMHelper != "" {
			t.Fatalf("mode 0444: %+v", hs)
		}
	}
	if err := os.Remove(sock); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sock, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	if hs := scanSockets(root); hs.VMHelper != "" {
		t.Fatalf("a regular file at the helper's path: %+v", hs)
	}
}

// listenAt binds a unix socket at path below root (dirs created) and
// returns its path.
func listenAt(t *testing.T, root, path string) string {
	t.Helper()
	p := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return p
}
