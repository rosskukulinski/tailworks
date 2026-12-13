package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/procsb"
)

// TestDoctorHostSocketsNamesVMHelper: tw doctor's host_sockets row names
// the root microVM helper's socket and its mode the way it names
// tailscaled's (issue #960): info while every workload is denied AF_UNIX,
// warn with the reason when a workload could reach it, "also" under a
// container-engine warning, and the summary line says it is reachable.
// Driven from fixture scan results; no root or helper needed.
func TestDoctorHostSocketsNamesVMHelper(t *testing.T) {
	t.Parallel()
	const sock = "/run/tailworks/vmhelper.sock"
	vmh := procsb.HostSockets{VMHelper: sock, VMHelperMode: os.ModeSocket | 0o666}
	sandboxed := func(string) string { return "" }
	exposed := func(string) string {
		return "Node app a/app listens on a unix socket (that mode keeps AF_UNIX sockets)"
	}

	st, d, fix := hostSocketsReport(vmh, sandboxed)
	if st != "info" || !strings.Contains(d, sock+" (the root microVM helper, mode 0666)") || !strings.Contains(d, "may be shared") || fix != "" {
		t.Fatalf("sandboxed: %s %q fix %q", st, d, fix)
	}
	if f := hostSocketsFact(d); f != "vmhelper.sock reachable" {
		t.Fatalf("fact %q for %q", f, d)
	}
	var b bytes.Buffer
	renderDoctorSummary(&b, []check{{Name: "host_sockets", Status: st, Detail: d, Group: "Isolation"}}, "/home/u", 100)
	if !strings.Contains(b.String(), "host sockets (vmhelper.sock reachable)") {
		t.Fatalf("the summary does not name the socket:\n%s", b.String())
	}

	st, d, fix = hostSocketsReport(vmh, exposed)
	if st != "warn" || !strings.Contains(d, sock+" (the root microVM helper, mode 0666) and Node app a/app listens on a unix socket") || !strings.Contains(d, "one tenant only") {
		t.Fatalf("exposed: %s %q", st, d)
	}
	// The helper allows hostd's uid by design: no dedicated user avoids its socket.
	if strings.Contains(fix, "dedicated user") || !strings.Contains(fix, "TCP listen mode") {
		t.Fatalf("exposed fix: %q", fix)
	}

	both := vmh
	both.Tailscaled = "/run/tailscale/tailscaled.sock"
	st, d, fix = hostSocketsReport(both, exposed)
	if st != "warn" || !strings.Contains(d, both.Tailscaled+" (the host's tailnet identity) and "+sock) || !strings.Contains(fix, "dedicated user") {
		t.Fatalf("both exposed: %s %q fix %q", st, d, fix)
	}
	st, d, _ = hostSocketsReport(both, sandboxed)
	if st != "info" || hostSocketsFact(d) != "tailscaled.sock, vmhelper.sock reachable" {
		t.Fatalf("both sandboxed: %s %q fact %q", st, d, hostSocketsFact(d))
	}

	hard := vmh
	hard.Hard = []string{"/var/run/docker.sock"}
	st, d, _ = hostSocketsReport(hard, sandboxed)
	if st != "warn" || !strings.Contains(d, "/var/run/docker.sock: root-equivalent") || !strings.Contains(d, "; also "+sock) {
		t.Fatalf("with a container engine: %s %q", st, d)
	}

	st, d, _ = hostSocketsReport(procsb.HostSockets{}, exposed)
	if st != "ok" || !strings.Contains(d, "root microVM helper's socket") || hostSocketsFact(d) != "" {
		t.Fatalf("nothing reachable: %s %q fact %q", st, d, hostSocketsFact(d))
	}
}
