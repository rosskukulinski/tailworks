package main

import (
	"path/filepath"

	"github.com/rosskukulinski/tailworks/internal/npminstall"
)

// The microVM guest of an npm install (issue #759): the opt-in package
// @tailworks/vm-<os>-<arch>, at the CLI's version, holds what a release
// tarball has in share/tailworks/vm (the guest kernel and image, and on
// Linux firecracker + jailer). See internal/npminstall/vm.go.

// npmFindVM is npminstall.FindVM (a var for tests).
var npmFindVM = npminstall.FindVM

// vmShareDir is the directory with this install's microVM guest: the
// release's share/tailworks/vm, or an npm install's guest package (at this
// version). The tarball's directory when neither has one, so messages name
// the usual place.
func vmShareDir() string {
	share := filepath.Join(filepath.Dir(exeDir()), "share", "tailworks", "vm")
	in, ok := npmSelf()
	if !ok || isFile(filepath.Join(share, "vmlinux")) {
		return share
	}
	if v, ok := npmFindVM(in); ok && v.Version == in.Version {
		return v.AssetDir()
	}
	return share
}

// npmGuestProblem is why an npm install has no usable microVM guest, and
// the command that adds it. ok is true when this isn't an npm install or
// its guest package is there at the CLI's version.
func npmGuestProblem() (reason, fix string, ok bool) {
	in, npm := npmSelf()
	if !npm {
		return "", "", true
	}
	v, found := npmFindVM(in)
	switch {
	case !found:
		return "this npm install (" + in.Package + ") has no microVM guest: the guest is a separate npm package, " + in.VMPackage() + " (about 90 MB to download)",
			in.VMInstallCommand() + "   then tw down && tw up", false
	case v.Version != in.Version:
		return "the microVM guest package " + v.Package + " is " + v.Version + " (in " + v.Dir + "), not this tailworks' " + in.Version + ", so tw doesn't use it",
			in.VMInstallCommand() + "   then tw down && tw up", false
	}
	return "", "", true
}

// npmGuestFact is doctorInstall's note on the guest package.
func npmGuestFact(in npminstall.Install) string {
	v, found := npmFindVM(in)
	switch {
	case !found:
		return "no microVM guest (process tier only; for the microVM tier and containers: " + in.VMInstallCommand() + ")"
	case v.Version != in.Version:
		return "microVM guest " + v.Package + " " + v.Version + " doesn't match, so it isn't used (" + in.VMInstallCommand() + ")"
	}
	return "microVM guest " + v.Package + " " + v.Version + " in " + v.Dir
}

// npmUpgradePackages is what `npm install -g` upgrades to version v: the
// CLI, and its guest package when one is installed (it must stay at the
// CLI's version).
func npmUpgradePackages(in npminstall.Install, v string) string {
	p := "tailworks@" + v
	if _, found := npmFindVM(in); found {
		p += " " + in.VMPackage() + "@" + v
	}
	return p
}

// npmUninstallPackages is what `npm uninstall -g` removes: tailworks, and
// its guest package when one is installed.
func npmUninstallPackages(in npminstall.Install) string {
	if _, found := npmFindVM(in); found {
		return "tailworks " + in.VMPackage()
	}
	return "tailworks"
}

// hostSetupMicroVMCommand is the one-time Linux setup for this install.
// sudo's PATH has neither ~/.tailworks/bin nor npm's bin, and npm's tw is
// a Node.js shim root may not find node for, so an npm install names its
// platform package's own bin/tw.
func hostSetupMicroVMCommand() string {
	if _, ok := npmSelf(); ok {
		return "sudo " + filepath.Join(exeDir(), "tw") + " host setup --microvm"
	}
	return "sudo ~/.tailworks/bin/tw host setup --microvm"
}
