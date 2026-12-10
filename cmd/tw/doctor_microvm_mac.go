package main

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/rosskukulinski/tailworks/hostd"
)

// tw doctor's microvm_tier row on macOS (issue #760), the counterpart of
// doctorMicroVM on Linux. The tier runs on Virtualization.framework with
// no setup: the guest kernel and image (the release's share/tailworks/vm,
// an npm install's @tailworks/vm-darwin-arm64, or ~/.tailworks/vm), a
// bin/tw-vz signed with the virtualization entitlement, and a tw-hostd
// started with them (it picks its tiers when it starts). The row names the
// first thing missing and its one fix. macMicroVMRow decides from probes
// (doctor_microvm_darwin.go gathers them), so every case is tested on any
// OS.

const macMicroVMRefused = ": microvm deployments and containers are refused here (tier_unavailable)"

// macVMProbe is what doctor found on this Mac.
type macVMProbe struct {
	// NPMWhy and NPMFix: an npm install without a usable guest package
	// (npmGuestProblem); "" otherwise.
	NPMWhy, NPMFix string
	// Kernel and Rootfs are the guest's paths (VMAsset); Have* whether
	// they exist.
	Kernel, Rootfs         string
	HaveKernel, HaveRootfs bool
	// VZ is bin/tw-vz next to tw; HaveVZ whether it exists; VZErr what
	// `tw-vz -check` said (nil: it can configure a VM), VZRosetta its
	// Rosetta for Linux state.
	VZ        string
	HaveVZ    bool
	VZErr     error
	VZRosetta string
	// Hostd is the running tw-hostd's status (nil: not running here).
	Hostd *hostd.StatusView
}

func macMicroVMRow(p macVMProbe) (string, string, string) {
	const restart = "then tw down && tw up (tw-hostd picks its tiers when it starts)"
	switch {
	case p.NPMWhy != "":
		return "warn", p.NPMWhy + macMicroVMRefused, p.NPMFix
	case !p.HaveKernel || !p.HaveRootfs:
		miss := p.Kernel
		if p.HaveKernel {
			miss = p.Rootfs
		}
		return "warn", "this install has no microVM guest (" + miss + " missing)" + macMicroVMRefused,
			"install the darwin-arm64 release tarball, which has it in share/tailworks/vm (" + getShCommand() + "), " + restart
	case !p.HaveVZ:
		return "warn", "no tw-vz (" + p.VZ + " missing), the VMM that runs each guest" + macMicroVMRefused,
			"reinstall the release (its bin/tw-vz is signed with the virtualization entitlement), " + restart
	case p.VZErr != nil:
		return "warn", "tw-vz can't configure a VM: " + p.VZErr.Error() + macMicroVMRefused,
			"check its signature (codesign -d --entitlements - " + p.VZ + " lists com.apple.security.virtualization); reinstall the release if it doesn't, " + restart
	}
	detail := "Virtualization.framework; guest kernel + image in " + filepath.Dir(p.Kernel) + "; tw-vz " + p.VZ
	if p.VZRosetta != "" {
		detail += " (Rosetta for Linux " + p.VZRosetta + ")"
	}
	if p.Hostd == nil {
		return "ok", detail + "; tw is not running here (tw up starts tw-hostd with the tier)", ""
	}
	if !slices.Contains(p.Hostd.Tiers, "microvm") {
		return "warn", detail + "; but the running tw-hostd has no microVM tier (it started without it, or failed to: tw logs --component hostd)", "tw down && tw up"
	}
	return "ok", detail + "; the running tw-hostd offers it (tiers " + strings.Join(p.Hostd.Tiers, ", ") + ")", ""
}
