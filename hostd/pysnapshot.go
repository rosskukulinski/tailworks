package hostd

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/gen"
)

// Pyodide baseline memory snapshots for Python Workers on the process tier
// (ADR-058, docs/python.md#cold-starts).
//
// A baseline snapshot is Pyodide's memory after start-up and before any of
// the app's files are mounted, so it holds no tenant code or data. hostd
// produces one per key (the workerd build + gen.PythonBaselineConfig: the
// compatibility date and flags) in a one-off sandboxed `workerd test` that
// runs only platform-written config, may write only its own work dir and
// has no network. The result is checked (header, type, size) and its
// SHA-256 recorded before it is renamed into
// <pyodide dir>/snapshots/<key>/, and the digest is checked again before
// every load. The serving workerd reads it under the pyodide dir it
// already has read-only; its sandbox gains nothing.
//
// Anything that goes wrong only costs speed: the instance starts without a
// snapshot, as before.

const (
	pySnapshotsDir = "snapshots"
	pySnapshotFile = "snapshot.bin" // the name workerd writes and --python-load-snapshot names
	pySnapshotSum  = "SHA256"
	// pySnapshotTimeout bounds one production (about a second on a laptop).
	pySnapshotTimeout = 2 * time.Minute
)

// pySnapMu serializes productions in this process; other processes sharing
// the dir (tw dev's per-user cache) race safely through the rename.
var pySnapMu sync.Mutex

// pythonSnapshotFor returns the directory holding the verified baseline
// snapshot for a Python app's tenant-py, producing it if needed, or "" for
// any other instance or if none can be had (logged; the instance starts
// without one).
func (h *Host) pythonSnapshotFor(app *bundle.App, pyDir string) string {
	if !app.Python || pyDir == "" {
		return ""
	}
	t0 := time.Now()
	dir, produced, err := h.pythonBaseline(app, pyDir)
	if err != nil {
		h.log.Warn("no Pyodide baseline snapshot: this Python Worker starts without one", "err", err)
		return ""
	}
	if produced {
		h.log.Info("produced a Pyodide baseline snapshot (once per host and compatibility date/flags)", "dir", dir, "ms", time.Since(t0).Milliseconds())
	}
	return dir
}

// pythonBaseline returns the key's verified snapshot dir under pyDir,
// producing it first when it is missing or fails verification.
func (h *Host) pythonBaseline(app *bundle.App, pyDir string) (dir string, produced bool, err error) {
	cfg := gen.PythonBaselineConfig(app)
	wd, err := workerdDigest(h.cfg.WorkerdBin)
	if err != nil {
		return "", false, err
	}
	sum := sha256.Sum256([]byte(wd + "\n" + cfg))
	root := filepath.Join(pyDir, pySnapshotsDir)
	dir = filepath.Join(root, hex.EncodeToString(sum[:16]))
	pySnapMu.Lock()
	defer pySnapMu.Unlock()
	if err := verifyPySnapshot(dir); err == nil {
		return dir, false, nil
	} else if _, serr := os.Stat(dir); !errors.Is(serr, os.ErrNotExist) {
		h.log.Warn("Pyodide baseline snapshot failed verification; producing it again", "dir", dir, "err", err)
		if err := os.RemoveAll(dir); err != nil {
			return "", false, err
		}
	}
	if err := h.producePySnapshot(root, dir, cfg, pyDir); err != nil {
		return "", false, err
	}
	return dir, true, verifyPySnapshot(dir)
}

// producePySnapshot runs the one-off sandboxed workerd that writes the
// baseline snapshot, checks its output and moves it to dir.
func (h *Host) producePySnapshot(root, dir, cfg, pyDir string) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	work, err := os.MkdirTemp(root, ".tmp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	out := filepath.Join(work, "out")
	if err := os.Mkdir(out, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(work, "config.capnp"), []byte(cfg), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(work, gen.PythonBaselineMain), nil, 0o644); err != nil {
		return err
	}
	// `workerd test` stores the snapshot and exits; with no test handler
	// (the main module is empty) its exit status is "no tests" or the
	// missing `workers` SDK, so the output file is what is checked.
	args := []string{"test", "config.capnp", "--experimental",
		"--pyodide-bundle-disk-cache-dir", pyDir, "--python-snapshot-dir", out, "--python-save-baseline-snapshot"}
	// The sandbox of a serving workerd, minus its sockets: it may write only
	// work, read the bundles and its own binary, and reach no network.
	sb := &instance{h: h, dir: work}
	cmd, err := sb.sandboxed(h.cfg.WorkerdBin, args, []string{work}, []string{h.cfg.WorkerdBin}, []string{pyDir}, nil, nil)
	if err != nil {
		return err
	}
	cmd.Dir = work
	cmd.Env = WorkerdEnv()
	var log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(pySnapshotTimeout):
		cmd.Process.Kill()
		<-done
		return fmt.Errorf("producing the snapshot took over %v", pySnapshotTimeout)
	}
	snap := filepath.Join(out, pySnapshotFile)
	digest, err := checkPySnapshot(snap)
	if err != nil {
		return fmt.Errorf("%w; workerd said: %s", err, lastLines(log.String(), 5)) // upgrade.go
	}
	if err := os.WriteFile(filepath.Join(out, pySnapshotSum), []byte(digest+"\n"), 0o444); err != nil {
		return err
	}
	if err := os.Chmod(snap, 0o444); err != nil {
		return err
	}
	if err := os.Rename(out, dir); err != nil {
		// Another process got there first: use its copy if it verifies.
		if verr := verifyPySnapshot(dir); verr == nil {
			return nil
		}
		return err
	}
	return nil
}

// verifyPySnapshot checks dir's snapshot against the digest recorded when
// it was produced (and its header): what workerd is given is what hostd
// produced and checked.
func verifyPySnapshot(dir string) error {
	want, err := os.ReadFile(filepath.Join(dir, pySnapshotSum))
	if err != nil {
		return err
	}
	got, err := checkPySnapshot(filepath.Join(dir, pySnapshotFile))
	if err != nil {
		return err
	}
	if got != strings.TrimSpace(string(want)) {
		return fmt.Errorf("pyodide snapshot %s: SHA-256 %s, produced as %s", dir, got, strings.TrimSpace(string(want)))
	}
	return nil
}

// Pyodide's snapshot format (workerd's pyodide-internal:snapshot): a
// 16-byte header (magic "\0snp", format version, offset of the memory,
// length of the JSON metadata), the metadata, then the linear memory from
// that offset (whole 64 KiB wasm pages).
const (
	pySnapMagic   = 0x706e7300
	pySnapHeader  = 16
	wasmPage      = 64 << 10
	pySnapMetaMax = 1 << 20
)

// checkPySnapshot checks that path is a whole baseline snapshot and returns
// its SHA-256 (hex).
func checkPySnapshot(path string) (string, error) { return checkPySnapshotOf(path, "baseline") }

// checkPySnapshotOf checks that path is a whole snapshot of type typ
// ("baseline" or "dedicated") and returns its SHA-256 (hex).
func checkPySnapshotOf(path, typ string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	var hdr [pySnapHeader]byte
	if _, err := io.ReadFull(io.TeeReader(f, h), hdr[:]); err != nil {
		return "", fmt.Errorf("pyodide snapshot %s: %w", path, err)
	}
	magic, off, metaLen := binary.LittleEndian.Uint32(hdr[0:]), int64(binary.LittleEndian.Uint32(hdr[8:])), int64(binary.LittleEndian.Uint32(hdr[12:]))
	if magic != pySnapMagic {
		return "", fmt.Errorf("pyodide snapshot %s: not a Pyodide snapshot", path)
	}
	if metaLen <= 0 || metaLen > pySnapMetaMax || pySnapHeader+metaLen > off || off >= st.Size() || (st.Size()-off)%wasmPage != 0 {
		return "", fmt.Errorf("pyodide snapshot %s: truncated or malformed (%d bytes, memory at %d)", path, st.Size(), off)
	}
	meta := make([]byte, metaLen)
	if _, err := io.ReadFull(io.TeeReader(f, h), meta); err != nil {
		return "", fmt.Errorf("pyodide snapshot %s: %w", path, err)
	}
	var m struct {
		Settings struct {
			SnapshotType string `json:"snapshotType"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(meta, &m); err != nil {
		return "", fmt.Errorf("pyodide snapshot %s: metadata: %w", path, err)
	}
	if m.Settings.SnapshotType != typ {
		// A dedicated snapshot holds an app's state: never shared as a
		// baseline (and a baseline isn't one app's dedicated snapshot).
		return "", fmt.Errorf("pyodide snapshot %s: type %q, want %s", path, m.Settings.SnapshotType, typ)
	}
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// workerdDigests caches the SHA-256 of each workerd binary (by path, size
// and mtime): the build is part of a snapshot's key.
var workerdDigests sync.Map

func workerdDigest(bin string) (string, error) {
	st, err := os.Stat(bin)
	if err != nil {
		return "", err
	}
	k := fmt.Sprintf("%s|%d|%d", bin, st.Size(), st.ModTime().UnixNano())
	if v, ok := workerdDigests.Load(k); ok {
		return v.(string), nil
	}
	f, err := os.Open(bin)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	d := hex.EncodeToString(h.Sum(nil))
	workerdDigests.Store(k, d)
	return d, nil
}

// pySnapshotArgs are tenant-py's workerd flags for loading dir's snapshot.
func pySnapshotArgs(dir string) []string {
	if dir == "" {
		return nil
	}
	return []string{"--python-snapshot-dir", dir, "--python-load-snapshot", pySnapshotFile}
}
