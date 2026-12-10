package hostd

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakePySnapshot is a snapshot file in Pyodide's layout: header, metadata
// of the given type, then pages of memory.
func fakePySnapshot(typ string, pages int, extra int) []byte {
	meta := []byte(`{"version":1,"settings":{"snapshotType":"` + typ + `"}}`)
	off := (pySnapHeader + len(meta) + 7) / 8 * 8
	b := make([]byte, off+pages*wasmPage+extra)
	binary.LittleEndian.PutUint32(b[0:], pySnapMagic)
	binary.LittleEndian.PutUint32(b[4:], 2)
	binary.LittleEndian.PutUint32(b[8:], uint32(off))
	binary.LittleEndian.PutUint32(b[12:], uint32(len(meta)))
	copy(b[pySnapHeader:], meta)
	return b
}

// TestCheckPySnapshot: only a whole baseline snapshot passes; a dedicated
// one (an app's state), a truncated one and anything else are refused.
func TestCheckPySnapshot(t *testing.T) {
	dir := t.TempDir()
	for name, c := range map[string]struct {
		b    []byte
		want string // "" = ok, else a substring of the error
	}{
		"baseline":  {fakePySnapshot("baseline", 2, 0), ""},
		"dedicated": {fakePySnapshot("dedicated", 2, 0), "want baseline"},
		"truncated": {fakePySnapshot("baseline", 2, -100), "truncated"},
		"no memory": {fakePySnapshot("baseline", 0, 0), "truncated"},
		"not one":   {[]byte(strings.Repeat("x", 70000)), "not a Pyodide snapshot"},
		"short":     {[]byte("\x00snp"), "EOF"},
	} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, c.b, 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := checkPySnapshot(p)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

// TestVerifyPySnapshot: a snapshot is used only if its bytes match the
// digest recorded when hostd produced it.
func TestVerifyPySnapshot(t *testing.T) {
	dir := t.TempDir()
	b := fakePySnapshot("baseline", 1, 0)
	os.WriteFile(filepath.Join(dir, pySnapshotFile), b, 0o644)
	sum, err := checkPySnapshot(filepath.Join(dir, pySnapshotFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyPySnapshot(dir); err == nil {
		t.Fatal("verified with no recorded digest")
	}
	os.WriteFile(filepath.Join(dir, pySnapshotSum), []byte(sum+"\n"), 0o444)
	if err := verifyPySnapshot(dir); err != nil {
		t.Fatal(err)
	}
	b[len(b)-1] ^= 1
	os.WriteFile(filepath.Join(dir, pySnapshotFile), b, 0o644)
	if err := verifyPySnapshot(dir); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("an altered snapshot verified: %v", err)
	}
}
