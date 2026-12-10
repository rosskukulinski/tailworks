package hostd

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/hostd/gen"
)

// Dedicated Pyodide snapshots (ADR-058 amendment, issue #768).
//
// A Python app whose compatibility date or flags select dedicated snapshots
// (gen.PythonWantsDedicated) starts, as on Cloudflare, from a snapshot taken
// after its own top level has run. That snapshot is the app's state (its
// code, its globals, anything its top level read, env values included), so:
//
//   - hostd produces it per workload and deployment, at the deployment's
//     first start on this host, by running the app's top level once: a
//     one-off `workerd test --python-save-snapshot` of the deployment's own
//     generated config (gen.Options.SnapshotRun: no listening socket, DO
//     storage on a scratch dir), under the host's process sandbox with only
//     its work dir writable, no network, no unix sockets under Landlock.
//     workerd allows no I/O at the top level (no fetch, no binding calls,
//     no storage), so the run can read env values and compute, and
//     nothing else; a top level that tries more fails the run, and the
//     deployment starts on the baseline instead. Under `tw dev` there is
//     no dedicated snapshot (like `wrangler dev`): every reload would pay
//     for the run.
//   - It lives in the workload's own state dir (<tenant>/workloads/<name>/
//     pysnap/<deployment>/), never in the shared Pyodide dir, with a
//     meta.json binding its SHA-256 to the tenant, workload, deployment,
//     tenant-py's definition and modules (gen.Result.PyDigest: code, flags,
//     vars, secrets) and the workerd build. All of it is checked before
//     every load; anything that doesn't match is removed and produced
//     again, never loaded.
//   - Only that workload's serving workerd can read it (one more read-only
//     path in its sandbox; pyodide.go), and only the deployment it was made
//     for. A microVM gets it in its bundle, checked by guestd, like the
//     baseline (pysnapshot_vm.go).
//   - A new deployment's snapshot replaces the old one; undeploy removes
//     them (it's a cache: a workload that comes back makes a new one).
//
// When there's no dedicated snapshot, tenant-py runs in baseline mode
// (disable_python_dedicated_snapshot) and loads the baseline, as before.

const (
	pyDedDir  = "pysnap"
	pyDedMeta = "meta.json"
	pyDedV    = 1
)

// pyDedicated is a verified dedicated snapshot for one instance.
type pyDedicated struct {
	dir    string // holds pySnapshotFile and pyDedMeta
	sum    string // the snapshot's SHA-256
	digest string // gen.Result.PyDigest it was made for
}

// pyDedicatedMeta is meta.json.
type pyDedicatedMeta struct {
	V          int    `json:"v"`
	Tenant     string `json:"tenant"`
	Workload   string `json:"workload"`
	Deployment string `json:"deployment"`
	PyDigest   string `json:"pyDigest"`
	Workerd    string `json:"workerdSHA256"`
	Snapshot   string `json:"snapshotSHA256"`
}

// pyDedicatedRoot is w's dedicated snapshots dir.
func (h *Host) pyDedicatedRoot(w *workload) string {
	return filepath.Join(h.doStorageDir(w), pyDedDir)
}

var safeDepID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// pyDedicatedDir is where depID's snapshot lives.
func (h *Host) pyDedicatedDir(w *workload, depID string) string {
	name := depID
	if !safeDepID.MatchString(name) {
		s := sha256.Sum256([]byte(depID))
		name = "d-" + hex.EncodeToString(s[:16])
	}
	return filepath.Join(h.pyDedicatedRoot(w), name)
}

// dropPyDedicated removes w's dedicated snapshots, except keep's (a dir
// name; "" for all).
func (h *Host) dropPyDedicated(w *workload, keep string) {
	root := h.pyDedicatedRoot(w)
	ents, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.Name() != keep {
			os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
	if keep == "" {
		os.Remove(root)
	}
}

// pyDedicatedFor returns the verified dedicated snapshot for this start of
// (w, depID), producing it when the deployment has none yet; nil when the
// app doesn't select dedicated snapshots, the tier can't use one, or it
// can't be had (logged): the instance then runs in baseline mode. opts are
// the instance's generate options.
func (h *Host) pyDedicatedFor(w *workload, depID string, app *bundle.App, tier, pyDir string, opts gen.Options) *pyDedicated {
	if !gen.PythonWantsDedicated(app) || h.cfg.ForceProcessTier {
		h.dropPyDedicated(w, "")
		return nil
	}
	if tier == bundle.TierMicroVM {
		if pyDir = h.guestPyodideHost(app); pyDir == "" { // pysnapshot_vm.go: the guest has the host's workerd
			return nil
		}
	}
	if pyDir == "" {
		return nil
	}
	t0 := time.Now()
	pd, produced, err := h.pyDedicated(w, depID, app, pyDir, opts)
	if err != nil {
		h.log.Warn("no dedicated Pyodide snapshot: this deployment runs its Python top level at every start, from the baseline snapshot",
			"workload", w.name, "deployment", depID, "err", err)
		return nil
	}
	if produced {
		h.log.Info("produced the deployment's dedicated Pyodide snapshot (ran its Python top level once)",
			"workload", w.name, "deployment", depID, "ms", time.Since(t0).Milliseconds())
	}
	return pd
}

func (h *Host) pyDedicated(w *workload, depID string, app *bundle.App, pyDir string, opts gen.Options) (*pyDedicated, bool, error) {
	wd, err := workerdDigest(h.cfg.WorkerdBin)
	if err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(h.cfg.RunDir, 0o700); err != nil {
		return nil, false, err
	}
	// The producer's own instance dir: the deployment's config, generated
	// for a run that serves nothing. Its PyDigest is the serving config's.
	work, err := os.MkdirTemp(h.cfg.RunDir, "pysnap-")
	if err != nil {
		return nil, false, err
	}
	defer os.RemoveAll(work)
	popts := opts
	popts.Dir, popts.DOStorage = filepath.Join(work, "inst"), filepath.Join(work, "do")
	popts.Guest, popts.Loopback, popts.Cluster = nil, nil, nil
	popts.PyDedicated, popts.SnapshotRun = true, true
	if err := os.Mkdir(popts.DOStorage, 0o700); err != nil {
		return nil, false, err
	}
	res, err := gen.Generate(app, popts)
	if err != nil {
		return nil, false, err
	}
	want := pyDedicatedMeta{V: pyDedV, Tenant: w.tenantID, Workload: w.name, Deployment: depID, PyDigest: res.PyDigest, Workerd: wd}
	dir := h.pyDedicatedDir(w, depID)
	pySnapMu.Lock() // pysnapshot.go: one production at a time
	defer pySnapMu.Unlock()
	if sum, err := verifyPyDedicated(dir, want); err == nil {
		return &pyDedicated{dir: dir, sum: sum, digest: res.PyDigest}, false, nil
	} else if _, serr := os.Stat(dir); serr == nil {
		h.log.Warn("dedicated Pyodide snapshot failed its check; producing it again", "workload", w.name, "dir", dir, "err", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		return nil, false, err
	}
	out := filepath.Join(work, "out")
	if err := os.Mkdir(out, 0o700); err != nil {
		return nil, false, err
	}
	args := []string{"test", "config.capnp", "--experimental",
		"--pyodide-bundle-disk-cache-dir", pyDir, "--python-snapshot-dir", out, "--python-save-snapshot"}
	// The serving workerd's sandbox, with only work writable (the config is
	// in it), the bundles and its binary readable, and no network.
	sb := &instance{h: h, dir: work, snapshotRun: true}
	cmd, err := sb.sandboxed(h.cfg.WorkerdBin, args, []string{work}, []string{h.cfg.WorkerdBin}, []string{pyDir}, nil, nil)
	if err != nil {
		return nil, false, err
	}
	cmd.Dir = popts.Dir
	cmd.Env = WorkerdEnv()
	var log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := runWithTimeout(cmd, pySnapshotTimeout); err != nil {
		return nil, false, err
	}
	snap := filepath.Join(out, pySnapshotFile)
	sum, err := checkPySnapshotOf(snap, "dedicated")
	if err != nil {
		return nil, false, fmt.Errorf("%w; workerd said: %s", err, lastLines(log.String(), 5)) // upgrade.go
	}
	want.Snapshot = sum
	mb, _ := json.Marshal(want)
	if err := os.WriteFile(filepath.Join(out, pyDedMeta), mb, 0o400); err != nil {
		return nil, false, err
	}
	if err := os.Chmod(snap, 0o400); err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return nil, false, err
	}
	if err := moveDir(out, dir); err != nil {
		return nil, false, err
	}
	// A new deployment's snapshot replaces the workload's older ones.
	h.dropPyDedicated(w, filepath.Base(dir))
	if _, err := verifyPyDedicated(dir, want); err != nil {
		return nil, false, err
	}
	return &pyDedicated{dir: dir, sum: sum, digest: res.PyDigest}, true, nil
}

// verifyPyDedicated checks dir's snapshot and meta.json against want (all
// but its Snapshot field) and returns the snapshot's SHA-256.
func verifyPyDedicated(dir string, want pyDedicatedMeta) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, pyDedMeta))
	if err != nil {
		return "", err
	}
	var m pyDedicatedMeta
	if err := json.Unmarshal(b, &m); err != nil {
		return "", fmt.Errorf("dedicated snapshot meta: %w", err)
	}
	want.Snapshot = m.Snapshot
	if m != want {
		return "", fmt.Errorf("dedicated snapshot %s was made for %+v, not %+v", dir, m, want)
	}
	sum, err := checkPySnapshotOf(filepath.Join(dir, pySnapshotFile), "dedicated")
	if err != nil {
		return "", err
	}
	if sum != m.Snapshot {
		return "", fmt.Errorf("dedicated snapshot %s: SHA-256 %s, produced as %s", dir, sum, m.Snapshot)
	}
	return sum, nil
}

// servingPySnapshot is the snapshot dir a process-tier instance loads: the
// dedicated one when the instance was generated for it (res.PyDigest is
// the one it was made for), the baseline in baseline mode, "" for none.
func (h *Host) servingPySnapshot(pd *pyDedicated, res *gen.Result, app *bundle.App, pyDir string) string {
	if pd == nil {
		return h.pythonSnapshotFor(app, pyDir) // pysnapshot.go
	}
	if res.PyDigest != pd.digest {
		h.log.Error("dedicated Pyodide snapshot doesn't match the generated config; starting without it", "workload", app.Name)
		return ""
	}
	return pd.dir
}

// guestPySnapshotFor ships the instance's snapshot to its microVM (see
// servingPySnapshot) and returns its SHA-256 for guestd, or "".
func (h *Host) guestPySnapshotFor(pd *pyDedicated, res *gen.Result, app *bundle.App, appDir string) string {
	if pd == nil {
		return h.guestPySnapshot(app, appDir) // pysnapshot_vm.go
	}
	if res.PyDigest != pd.digest {
		h.log.Error("dedicated Pyodide snapshot doesn't match the generated config; starting without it", "workload", app.Name)
		return ""
	}
	return h.shipPySnapshot(filepath.Join(pd.dir, pySnapshotFile), pd.sum, appDir)
}

// moveDir renames src to dst, or copies its files across file systems.
func moveDir(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := os.Mkdir(dst, 0o700); err != nil {
		return err
	}
	ents, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if err := linkOrCopy(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil { // pysnapshot_vm.go
			os.RemoveAll(dst)
			return err
		}
	}
	return nil
}

// runWithTimeout runs cmd, killing it after d. Its exit status isn't an
// error: `workerd test` reports "no tests" (the output is what's checked).
func runWithTimeout(cmd *exec.Cmd, d time.Duration) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
		return nil
	case <-time.After(d):
		cmd.Process.Kill()
		<-done
		return errors.New("producing the snapshot took over " + d.String())
	}
}
