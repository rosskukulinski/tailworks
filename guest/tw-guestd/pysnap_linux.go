package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/rosskukulinski/tailworks/guest/proto"
)

// A Python app's Pyodide baseline snapshot (ADR-python-snapshots): the
// host produced it, put it in the bundle (AppDir/pysnap/snapshot.bin) and
// sent its SHA-256 in the config. guestd checks the file against that
// digest before workerd starts and adds the flags that load it only if it
// matches; otherwise workerd starts without a snapshot, as it would with
// none. The result is kept for workerd restarts.

var pySnap struct {
	sync.Mutex
	sum  string // the digest checked
	args []string
}

// workerdArgv is workerd's argv: the config's, plus the snapshot flags
// when the config names a snapshot and the file matches it.
func (g *guest) workerdArgv() []string {
	cfg := g.config()
	return append(append([]string{}, cfg.WorkerdArgs...), pySnapshotArgs(proto.AppDir, cfg.PySnapshotSHA256)...)
}

// pySnapshotArgs checks appDir's snapshot against sum ("" = none).
func pySnapshotArgs(appDir, sum string) []string {
	if sum == "" {
		return nil
	}
	pySnap.Lock()
	defer pySnap.Unlock()
	if pySnap.sum == sum {
		return pySnap.args
	}
	dir := filepath.Join(appDir, proto.PySnapshotDir)
	got, err := fileSHA256(filepath.Join(dir, proto.PySnapshotFile))
	var args []string
	switch {
	case err != nil:
		logf("python snapshot: %v; starting workerd without it", err)
	case got != sum:
		logf("python snapshot: SHA-256 %s, the host sent %s; starting workerd without it", got, sum)
		os.RemoveAll(dir)
	default:
		args = []string{"--python-snapshot-dir", dir, "--python-load-snapshot", proto.PySnapshotFile}
	}
	pySnap.sum, pySnap.args = sum, args
	return args
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
