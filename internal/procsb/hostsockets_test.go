package procsb_test

import (
	"os"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/procsb"
)

// TestHostSocketsViaUnix: ViaUnix names the sockets a workload reaches
// only through AF_UNIX (tailscaled's, and the root microVM helper's with
// its mode), "" for none or for container engines alone; Empty counts all
// three kinds. Every platform: the type is shared, the scan is Linux-only.
func TestHostSocketsViaUnix(t *testing.T) {
	t.Parallel()
	var none procsb.HostSockets
	if !none.Empty() || none.ViaUnix() != "" {
		t.Fatalf("zero value: Empty %v, ViaUnix %q", none.Empty(), none.ViaUnix())
	}
	hard := procsb.HostSockets{Hard: []string{"/var/run/docker.sock"}}
	if hard.Empty() || hard.ViaUnix() != "" {
		t.Fatalf("container engine only: Empty %v, ViaUnix %q", hard.Empty(), hard.ViaUnix())
	}
	vmh := procsb.HostSockets{VMHelper: "/run/tailworks/vmhelper.sock", VMHelperMode: os.ModeSocket | 0o666}
	if vmh.Empty() {
		t.Fatal("the helper's socket alone counts")
	}
	if d, want := vmh.ViaUnix(), "/run/tailworks/vmhelper.sock (the root microVM helper, mode 0666)"; d != want {
		t.Fatalf("ViaUnix = %q, want %q", d, want)
	}
	both := vmh
	both.Tailscaled = "/run/tailscale/tailscaled.sock"
	if d, want := both.ViaUnix(), "/run/tailscale/tailscaled.sock (the host's tailnet identity) and /run/tailworks/vmhelper.sock (the root microVM helper, mode 0666)"; d != want {
		t.Fatalf("ViaUnix = %q, want %q", d, want)
	}
	if d := (procsb.HostSockets{VMHelper: "/run/tailworks/vmhelper.sock"}).ViaUnix(); strings.Contains(d, "mode") {
		t.Fatalf("an unknown mode is not printed: %q", d)
	}
}
