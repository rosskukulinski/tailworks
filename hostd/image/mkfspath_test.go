package image

import (
	"os"
	"path/filepath"
	"testing"
)

// mkfs.erofs off PATH (a LaunchAgent's PATH has no /opt/homebrew/bin) is
// still found where Homebrew puts it.
func TestLookMkfsErofsFallback(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	old := mkfsErofsFallbacks
	t.Cleanup(func() { mkfsErofsFallbacks = old })
	mk := filepath.Join(t.TempDir(), "mkfs.erofs")
	mkfsErofsFallbacks = []string{mk}
	if _, err := lookMkfsErofs(); err == nil {
		t.Fatal("found a mkfs.erofs that doesn't exist")
	}
	if err := os.WriteFile(mk, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if p, err := lookMkfsErofs(); err != nil || p != mk {
		t.Fatalf("fallback: %q %v", p, err)
	}
	if err := (&Store{}).Check(); err != nil {
		t.Fatalf("Store.Check with the fallback: %v", err)
	}
}
