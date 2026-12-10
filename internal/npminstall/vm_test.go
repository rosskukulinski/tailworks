package npminstall

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mkvm(t *testing.T, dir, name, version string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "vm"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"`+name+`","version":"`+version+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The guest package is found where Node would resolve it from the
// platform package: a global install (beside tailworks in
// <prefix>/lib/node_modules) and a project install (beside the platform
// package). Its version must be the CLI's.
func TestFindVM(t *testing.T) {
	root := t.TempDir()
	cliGlobal := filepath.Join(root, "g", "lib", "node_modules", "tailworks", "node_modules", "@tailworks", "cli-darwin-arm64")
	mkpkg(t, cliGlobal, "@tailworks/cli-darwin-arm64")
	in, ok := At(cliGlobal)
	if !ok {
		t.Fatal("platform package not recognised")
	}
	if in.Target() != "darwin-arm64" || in.VMPackage() != "@tailworks/vm-darwin-arm64" || in.VMInstallCommand() != "npm install -g @tailworks/vm-darwin-arm64@1.2.3" {
		t.Fatalf("names: %s %s %s", in.Target(), in.VMPackage(), in.VMInstallCommand())
	}
	if _, ok := FindVM(in); ok {
		t.Fatal("found a guest package that isn't installed")
	}
	if d, found, err := VMDir(in); d != "" || found || err != nil {
		t.Fatalf("VMDir without a guest: %q %v %v", d, found, err)
	}

	// Another target's guest, or another package at the path, doesn't count.
	mkvm(t, filepath.Join(root, "g", "lib", "node_modules", "@tailworks", "vm-linux-arm64"), "@tailworks/vm-linux-arm64", "1.2.3")
	if _, ok := FindVM(in); ok {
		t.Fatal("another target's guest package")
	}

	vmGlobal := filepath.Join(root, "g", "lib", "node_modules", "@tailworks", "vm-darwin-arm64")
	mkvm(t, vmGlobal, "@tailworks/vm-darwin-arm64", "1.2.3")
	v, ok := FindVM(in)
	if !ok || v.Dir != vmGlobal || v.Version != "1.2.3" || v.AssetDir() != filepath.Join(vmGlobal, "vm") {
		t.Fatalf("global: %+v %v", v, ok)
	}
	if d, found, err := VMDir(in); d != filepath.Join(vmGlobal, "vm") || !found || err != nil {
		t.Fatalf("VMDir: %q %v %v", d, found, err)
	}

	// A guest from another release is found but refused, with the fix.
	mkvm(t, vmGlobal, "@tailworks/vm-darwin-arm64", "1.2.2")
	d, found, err := VMDir(in)
	if d != "" || !found || err == nil || !strings.Contains(err.Error(), "npm install -g @tailworks/vm-darwin-arm64@1.2.3") {
		t.Fatalf("mismatch: %q %v %v", d, found, err)
	}

	// A project install: both in the project's node_modules/@tailworks.
	cliProj := filepath.Join(root, "proj", "node_modules", "@tailworks", "cli-darwin-arm64")
	mkpkg(t, cliProj, "@tailworks/cli-darwin-arm64")
	vmProj := filepath.Join(root, "proj", "node_modules", "@tailworks", "vm-darwin-arm64")
	mkvm(t, vmProj, "@tailworks/vm-darwin-arm64", "1.2.3")
	in, _ = At(cliProj)
	if v, ok := FindVM(in); !ok || v.Dir != vmProj {
		t.Fatalf("project: %+v %v", v, ok)
	}
}
