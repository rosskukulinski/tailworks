package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd"
)

// macOS's microvm_tier row (issue #760): one reason and one fix for each
// way the tier is off, and ok when the guest, tw-vz and tw-hostd are in
// order. Decided from probes, so it runs on every OS.
func TestMacMicroVMRow(t *testing.T) {
	good := macVMProbe{
		Kernel: "/p/share/tailworks/vm/vmlinux", Rootfs: "/p/share/tailworks/vm/rootfs.ext4", HaveKernel: true, HaveRootfs: true,
		VZ: "/p/bin/tw-vz", HaveVZ: true, VZRosetta: "installed",
	}
	with := func(f func(*macVMProbe)) macVMProbe { p := good; f(&p); return p }
	for _, c := range []struct {
		name               string
		p                  macVMProbe
		st, detail, fixHas string
	}{
		{"npm install without the guest", with(func(p *macVMProbe) {
			p.NPMWhy, p.NPMFix = "this npm install (@tailworks/cli-darwin-arm64) has no microVM guest", "npm install -g @tailworks/vm-darwin-arm64@0.7.0   then tw down && tw up"
		}), "warn", "has no microVM guest: microvm deployments and containers are refused", "npm install -g @tailworks/vm-darwin-arm64@0.7.0"},
		{"no guest in share/tailworks/vm", with(func(p *macVMProbe) { p.HaveKernel = false }), "warn", "/p/share/tailworks/vm/vmlinux missing", "release tarball"},
		{"no rootfs", with(func(p *macVMProbe) { p.HaveRootfs = false }), "warn", "rootfs.ext4 missing", "release tarball"},
		{"tw-vz missing", with(func(p *macVMProbe) { p.HaveVZ = false }), "warn", "no tw-vz (/p/bin/tw-vz missing)", "reinstall the release"},
		{"tw-vz unsigned", with(func(p *macVMProbe) { p.VZErr = errors.New("exit status 1: invalid entitlement") }), "warn", "tw-vz can't configure a VM: exit status 1", "codesign -d --entitlements - /p/bin/tw-vz"},
		{"hostd started without the tier", with(func(p *macVMProbe) { p.Hostd = &hostd.StatusView{Tiers: []string{"process"}} }), "warn", "running tw-hostd has no microVM tier", "tw down && tw up"},
		{"not running", good, "ok", "tw is not running here", ""},
		{"running with the tier", with(func(p *macVMProbe) { p.Hostd = &hostd.StatusView{Tiers: []string{"process", "microvm", "containers"}} }), "ok", "offers it", ""},
	} {
		st, d, fix := macMicroVMRow(c.p)
		if st != c.st || !strings.Contains(d, c.detail) || !strings.Contains(fix, c.fixHas) || (c.fixHas == "" && fix != "") {
			t.Errorf("%s: %s %q fix %q", c.name, st, d, fix)
		}
	}
}

// The containers row names why the microVM tier is off instead of only
// saying it is.
func TestContainersNamesMicroVMReason(t *testing.T) {
	off := hostd.StatusView{ContainersOff: "needs the microVM tier"}
	st, d, fix := doctorContainersFor(off, func() (string, string) { return "no tw-vz (/p/bin/tw-vz missing)", "reinstall the release" })
	if st != "skip" || d != "needs the microVM tier, which is off here: no tw-vz (/p/bin/tw-vz missing)" || fix != "reinstall the release" {
		t.Fatalf("%s %q %q", st, d, fix)
	}
	if _, d, _ := doctorContainersFor(off, func() (string, string) { return "", "" }); d != "needs the microVM tier, which is off here" {
		t.Fatalf("no reason: %q", d)
	}
}
