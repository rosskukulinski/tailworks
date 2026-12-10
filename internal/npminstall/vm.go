package npminstall

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The microVM guest for an npm install (issue #759; ADR-041 "npm: the
// microVM guest"). The platform package leaves out the release tarball's
// share/tailworks/vm (kernel, rootfs, and on Linux firecracker + jailer,
// ~265 MB); an opt-in package per target carries it, made from the same
// signed tarball and published at the same version:
//
//	npm install -g @tailworks/vm-<os>-<arch>
//
// Its vm/ directory is the tarball's share/tailworks/vm. tw finds it the way
// Node resolves a package from the platform package's directory (so a
// global install of both, or both in one project, works), and uses it only
// at the CLI's own version: a guest from another release could disagree
// with the host about the guest protocol.

// VMPackagePrefix starts every guest package's name.
const VMPackagePrefix = "@tailworks/vm-"

// VM is a guest package found next to a platform package.
type VM struct {
	Dir     string // the package directory
	Package string // e.g. @tailworks/vm-darwin-arm64
	Version string
}

// AssetDir is the guest's files (the tarball's share/tailworks/vm).
func (v VM) AssetDir() string { return filepath.Join(v.Dir, "vm") }

// Target is the release target, e.g. darwin-arm64.
func (i Install) Target() string { return strings.TrimPrefix(i.Package, PackagePrefix) }

// VMPackage is the guest package for this install's target.
func (i Install) VMPackage() string { return VMPackagePrefix + i.Target() }

// VMInstallCommand installs the guest that matches this install.
func (i Install) VMInstallCommand() string {
	return "npm install -g " + i.VMPackage() + "@" + i.Version
}

// FindVM looks for the install's guest package the way Node's require
// would from the platform package: <ancestor>/node_modules/@tailworks/vm-…
// for each ancestor of i.Dir. A global install puts the platform package
// in <prefix>/lib/node_modules/tailworks/node_modules/@tailworks/ and the
// guest in <prefix>/lib/node_modules/@tailworks/; a project install puts
// both in the project's node_modules/@tailworks/. ok is false when there
// is none (any version).
func FindVM(i Install) (VM, bool) {
	if i.Dir == "" || i.Package == "" {
		return VM{}, false
	}
	name := i.VMPackage()
	rel := filepath.FromSlash(name)
	for d := filepath.Clean(i.Dir); ; {
		if filepath.Base(d) != "node_modules" {
			if v, ok := vmAt(filepath.Join(d, "node_modules", rel), name); ok {
				return v, true
			}
		}
		p := filepath.Dir(d)
		if p == d {
			return VM{}, false
		}
		d = p
	}
}

func vmAt(dir, name string) (VM, bool) {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return VM{}, false
	}
	var p struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if json.Unmarshal(b, &p) != nil || p.Name != name {
		return VM{}, false
	}
	return VM{Dir: dir, Package: p.Name, Version: p.Version}, true
}

// VMDir is the guest directory to use for an npm install: the guest
// package's vm/ when its version is the CLI's. found is false when no guest
// package is installed; err says why a found one can't be used (another
// version) and which command fixes it.
func VMDir(i Install) (dir string, found bool, err error) {
	v, ok := FindVM(i)
	if !ok {
		return "", false, nil
	}
	if v.Version != i.Version {
		return "", true, fmt.Errorf("%s %s (in %s) is not this tailworks' version %s, so tw won't use its microVM guest: %s",
			v.Package, v.Version, v.Dir, i.Version, i.VMInstallCommand())
	}
	return v.AssetDir(), true, nil
}

// SelfVMDir is VMDir for the running executable ("" when it isn't an npm
// install or has no usable guest package).
func SelfVMDir() string {
	in, ok := Self()
	if !ok {
		return ""
	}
	d, _, err := VMDir(in)
	if err != nil {
		return ""
	}
	return d
}
