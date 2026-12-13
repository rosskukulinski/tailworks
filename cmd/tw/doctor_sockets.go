package main

import (
	"path/filepath"
	"strings"

	"github.com/rosskukulinski/tailworks/internal/procsb"
)

// hostSocketsReport is the host_sockets check's verdict on a scan
// (procsb.ScanHostSockets; a fixture in tests). Container engines are
// root-equivalent for tailworks itself: warn, and tailworks refuses a
// second tenant. tailscaled's socket (the host's tailnet identity) and the
// root microVM helper's (named with its mode; issue #960) are info only
// while every workload is denied AF_UNIX (Landlock+seccomp, no
// unix-listening Node app): exposed says why that is not so
// (tailscaledExposed), and then they warn too. tw up
// --insecure-shared-host overrides the refusal.
func hostSocketsReport(hs procsb.HostSockets, exposed func(sockets string) string) (string, string, string) {
	fix := "run tailworks as a dedicated user that can't reach those sockets and isn't in the docker/podman/lxd groups"
	viaUnix := hs.ViaUnix()
	if len(hs.Hard) > 0 {
		d := "this user can reach " + strings.Join(hs.Hard, ", ") + ": root-equivalent for tw-hostd itself, so tailworks serves one tenant only here (tw tenant add refuses unless tw up --insecure-shared-host)"
		if viaUnix != "" {
			d += "; also " + viaUnix
		}
		return "warn", d, fix
	}
	if viaUnix == "" {
		return "ok", "this user can't reach the system tailscaled's socket, the root microVM helper's socket or a container engine (docker/containerd/podman/lxd) and is in none of their groups", ""
	}
	if why := exposed(viaUnix); why != "" {
		// The helper's socket is 0666 and the helper allows hostd's uid by
		// design, so only the sandbox keeps workloads off it; tailscaled's
		// a dedicated user can avoid.
		sfix := "enable Landlock and use TCP listen mode for Node apps"
		if hs.Tailscaled != "" {
			sfix = fix + ", or " + sfix
		}
		return "warn", "this user can reach " + viaUnix + " and " + why + ", so tailworks serves one tenant only here (tw tenant add refuses unless tw up --insecure-shared-host)", sfix
	}
	return "info", "this user can reach " + viaUnix + "; workloads can't (seccomp denies them AF_UNIX), so the host may be shared", ""
}

// hostSocketsFact is the summary line's fact for a passing host_sockets
// row: the reachable sockets by name ("tailscaled.sock, vmhelper.sock
// reachable"), "" when this user reaches none.
func hostSocketsFact(detail string) string {
	var names []string
	for _, f := range strings.Fields(detail) {
		if strings.HasSuffix(f, ".sock") {
			names = append(names, filepath.Base(f))
		}
	}
	if len(names) == 0 {
		return ""
	}
	return strings.Join(names, ", ") + " reachable"
}
