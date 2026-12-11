package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/internal/npminstall"
)

func stubNPMFindVM(t *testing.T, v npminstall.VM, ok bool) {
	t.Helper()
	old := npmFindVM
	npmFindVM = func(npminstall.Install) (npminstall.VM, bool) { return v, ok }
	t.Cleanup(func() { npmFindVM = old })
}

// An npm install without its guest package (issue #759): doctor's install
// and containers rows and the upgrade command say how to add it, and a
// guest at another version is refused with the command that fixes it.
func TestNPMGuest(t *testing.T) {
	in := npminstall.Install{Dir: "/g/lib/node_modules/tailworks/node_modules/@tailworks/cli-darwin-arm64", Package: "@tailworks/cli-darwin-arm64", Version: "0.7.0"}
	stubNPMSelf(t, in, true)
	const fix = "npm install -g @tailworks/vm-darwin-arm64@0.7.0"
	offHost := hostd.StatusView{ContainersOff: "needs the microVM tier"}

	stubNPMFindVM(t, npminstall.VM{}, false)
	why, f, ok := npmGuestProblem()
	if ok || !strings.Contains(why, "has no microVM guest") || !strings.HasPrefix(f, fix) {
		t.Fatalf("no guest: %q %q %v", why, f, ok)
	}
	if _, d, _ := doctorInstall(); !strings.Contains(d, "no microVM guest") || !strings.Contains(d, fix) {
		t.Fatalf("doctor install (no guest): %s", d)
	}
	if st, d, f := doctorContainersFor(offHost, npmOffWhy); st != "skip" || !strings.Contains(d, "has no microVM guest") || !strings.HasPrefix(f, fix) {
		t.Fatalf("containers (no guest): %s %s %s", st, d, f)
	}
	if got := npmUninstallPackages(in); got != "tailworks" {
		t.Fatalf("uninstall (no guest) = %q", got)
	}
	if got := upgradeCommand("0.8.0"); got != "tw backup && tw down && npm install -g tailworks@0.8.0 && tw up" {
		t.Fatalf("upgradeCommand (no guest) = %q", got)
	}

	stubNPMFindVM(t, npminstall.VM{Dir: "/g/lib/node_modules/@tailworks/vm-darwin-arm64", Package: "@tailworks/vm-darwin-arm64", Version: "0.6.0"}, true)
	why, f, ok = npmGuestProblem()
	if ok || !strings.Contains(why, "is 0.6.0") || !strings.HasPrefix(f, fix) {
		t.Fatalf("mismatch: %q %q %v", why, f, ok)
	}
	if st, d, _ := doctorContainersFor(offHost, npmOffWhy); st != "skip" || !strings.Contains(d, "is 0.6.0") {
		t.Fatalf("containers (mismatch): %s %s", st, d)
	}
	if got := npmUninstallPackages(in); got != "tailworks @tailworks/vm-darwin-arm64" {
		t.Fatalf("uninstall = %q", got)
	}
	// Upgrading keeps the guest at the CLI's version.
	if got := upgradeCommand("0.8.0"); got != "tw backup && tw down && npm install -g tailworks@0.8.0 @tailworks/vm-darwin-arm64@0.8.0 && tw up" {
		t.Fatalf("upgradeCommand (guest) = %q", got)
	}

	stubNPMFindVM(t, npminstall.VM{Dir: "/g/lib/node_modules/@tailworks/vm-darwin-arm64", Package: "@tailworks/vm-darwin-arm64", Version: "0.7.0"}, true)
	if _, _, ok := npmGuestProblem(); !ok {
		t.Fatal("a guest at the CLI's version is a problem")
	}
	if _, d, _ := doctorInstall(); !strings.Contains(d, "microVM guest @tailworks/vm-darwin-arm64 0.7.0") {
		t.Fatalf("doctor install (guest): %s", d)
	}
	if got := vmShareDir(); got != "/g/lib/node_modules/@tailworks/vm-darwin-arm64/vm" {
		t.Fatalf("vmShareDir = %q", got)
	}
	if _, d, _ := doctorContainersFor(offHost, npmOffWhy); d != "needs the microVM tier, which is off here" {
		t.Fatalf("containers (guest, tier off for another reason): %s", d)
	}

	// sudo runs the platform package's tw itself (not the Node.js shim).
	if got := hostSetupMicroVMCommand(); got != "sudo "+filepath.Join(exeDir(), "tw")+" host setup --microvm" {
		t.Fatalf("setup command (npm) = %q", got)
	}

	stubNPMSelf(t, npminstall.Install{}, false)
	if _, _, ok := npmGuestProblem(); !ok {
		t.Fatal("not npm: a problem")
	}
	if got := hostSetupMicroVMCommand(); got != "sudo ~/.tailworks/bin/tw host setup --microvm" {
		t.Fatalf("setup command (tarball) = %q", got)
	}
}

// npmOffWhy is the containers row's reason from npmGuestProblem alone.
func npmOffWhy() (string, string) {
	if why, fix, ok := npmGuestProblem(); !ok {
		return why, fix
	}
	return "", ""
}
