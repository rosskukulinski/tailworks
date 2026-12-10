//go:build darwin

package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/rosskukulinski/tailworks/hostd/vm"
	"github.com/rosskukulinski/tailworks/internal/hostdrun"
)

// doctorMacHost adds macOS's microvm_tier row (doctor_microvm_mac.go).
func doctorMacHost(run func(string, func() (string, string, string)), s *state) {
	run("microvm_tier", func() (string, string, string) {
		p := macProbe()
		if hv, ok := containersHostStatus(s); ok { // doctor_containers.go
			p.Hostd = &hv
		}
		return macMicroVMRow(p)
	})
}

// microVMOffWhy is why this Mac has no microVM tier, for the containers
// row ("" when the guest and tw-vz are in order).
func microVMOffWhy(*state) (string, string) {
	st, d, fix := macMicroVMRow(macProbe())
	if st == "ok" {
		return "", ""
	}
	return strings.TrimSuffix(d, macMicroVMRefused), fix
}

var (
	macProbeOnce sync.Once
	macProbeVal  macVMProbe
)

// macProbe looks at this Mac once per tw doctor (tw-vz -check runs once).
func macProbe() macVMProbe {
	macProbeOnce.Do(func() {
		home, _ := os.UserHomeDir()
		p := macVMProbe{
			Kernel: hostdrun.VMAsset(home, "vmlinux"),
			Rootfs: hostdrun.VMAsset(home, "rootfs.ext4"),
			VZ:     filepath.Join(exeDir(), "tw-vz"),
		}
		if why, fix, ok := npmGuestProblem(); !ok { // npm_vm.go
			p.NPMWhy, p.NPMFix = why, fix
		}
		p.HaveKernel, p.HaveRootfs, p.HaveVZ = isFile(p.Kernel), isFile(p.Rootfs), isFile(p.VZ)
		if p.NPMWhy == "" && p.HaveKernel && p.HaveRootfs && p.HaveVZ {
			p.VZRosetta, p.VZErr = vm.Check(vm.Config{VMM: p.VZ, Kernel: p.Kernel, Rootfs: p.Rootfs})
		}
		macProbeVal = p
	})
	return macProbeVal
}
