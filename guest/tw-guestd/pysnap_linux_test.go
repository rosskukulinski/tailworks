package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/guest/proto"
)

// TestPySnapshotArgs: guestd loads the host's Pyodide snapshot only when
// the file matches the digest the host sent; a missing or altered file
// means workerd starts without one (and the altered file is removed).
func TestPySnapshotArgs(t *testing.T) {
	reset := func() { pySnap.sum, pySnap.args = "", nil }
	app := t.TempDir()
	dir := filepath.Join(app, proto.PySnapshotDir)
	os.MkdirAll(dir, 0o755)
	body := []byte("a snapshot")
	s := sha256.Sum256(body)
	sum := hex.EncodeToString(s[:])
	os.WriteFile(filepath.Join(dir, proto.PySnapshotFile), body, 0o444)

	reset()
	if a := pySnapshotArgs(app, ""); a != nil {
		t.Fatalf("no digest: %v", a)
	}
	reset()
	want := []string{"--python-snapshot-dir", dir, "--python-load-snapshot", proto.PySnapshotFile}
	if a := pySnapshotArgs(app, sum); !slices.Equal(a, want) {
		t.Fatalf("matching file: %v", a)
	}
	reset()
	if a := pySnapshotArgs(app, strings.Repeat("0", 64)); a != nil {
		t.Fatalf("altered digest: %v", a)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("a snapshot that failed its check was left in place")
	}
	reset()
	if a := pySnapshotArgs(app, sum); a != nil {
		t.Fatalf("missing file: %v", a)
	}
}
