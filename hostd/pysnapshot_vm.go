package hostd

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rosskukulinski/tailworks/guest/proto"
	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/internal/pyodide"
	"github.com/rosskukulinski/tailworks/internal/version"
)

// Pyodide baseline snapshots on the microVM tier (ADR-058
// decision 5). hostd produces the baseline on the host exactly as for the
// process tier (pysnapshot.go) and ships it in the VM's bundle (the
// instance dir: the config drive of a cold boot, the load of a pool or
// restored VM), with its SHA-256 in the guest config. guestd checks the
// file against it and only then has workerd load it
// (guest/tw-guestd/pysnap_linux.go).
//
// A snapshot only fits the workerd build that made it, and the host's
// workerd made it: so hostd ships one only when its workerd is the guest
// image's (manifest.json). Otherwise, or if anything fails, the VM starts
// without a snapshot, as before.

// guestWorkerder is a microVM backend that knows its guest image's workerd
// build (hostd/vm.Backend).
type guestWorkerder interface {
	GuestWorkerd() (version, sha256 string, err error)
}

// guestPySnapshot puts a Python app's baseline snapshot into appDir
// (proto.PySnapshotDir) for its microVM and returns its SHA-256, or ""
// for none.
func (h *Host) guestPySnapshot(app *bundle.App, appDir string) string {
	if !app.Python {
		return ""
	}
	pyDir := h.guestPyodideHost(app)
	if pyDir == "" {
		return ""
	}
	dir := h.pythonSnapshotFor(app, pyDir) // pysnapshot.go: produced and verified
	if dir == "" {
		return ""
	}
	sum, err := os.ReadFile(filepath.Join(dir, pySnapshotSum))
	if err != nil {
		return ""
	}
	return h.shipPySnapshot(filepath.Join(dir, pySnapshotFile), strings.TrimSpace(string(sum)), appDir)
}

// guestPyodideHost returns the host's Pyodide bundle dir (fetching the
// pins once) when a snapshot this host makes can run in its microVMs: the
// guest image's workerd is this host's build. "" otherwise (logged).
func (h *Host) guestPyodideHost(app *bundle.App) string {
	gw, ok := h.cfg.VM.(guestWorkerder)
	if !ok {
		return ""
	}
	gv, gsum, err := gw.GuestWorkerd()
	if err != nil {
		h.log.Warn("no Pyodide snapshot for this microVM: can't read the guest image's workerd build", "err", err)
		return ""
	}
	hsum, err := workerdDigest(h.cfg.WorkerdBin)
	if err != nil {
		h.log.Warn("no Pyodide snapshot for this microVM", "err", err)
		return ""
	}
	if why := guestWorkerdMismatch(hsum, workerdVersionLine(h.cfg.WorkerdBin, hsum), gv, gsum); why != "" {
		h.log.Info("no Pyodide snapshot for this microVM: "+why, "workload", app.Name)
		return ""
	}
	pyDir := h.pyodideDir()
	ctx, cancel := context.WithTimeout(h.ctx, 10*time.Minute)
	defer cancel()
	if err := pyodide.Ensure(ctx, pyDir, h.cfg.PyodideURL); err != nil {
		h.log.Warn("no Pyodide snapshot for this microVM: the host has no Pyodide bundles to make one", "err", err)
		return ""
	}
	return pyDir
}

// shipPySnapshot puts the snapshot file (whose SHA-256 is sum, checked by
// the caller) into appDir for the guest and returns sum, or "".
func (h *Host) shipPySnapshot(file, sum, appDir string) string {
	dst := filepath.Join(appDir, proto.PySnapshotDir)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return ""
	}
	if err := linkOrCopy(file, filepath.Join(dst, proto.PySnapshotFile)); err != nil {
		h.log.Warn("no Pyodide snapshot for this microVM", "err", err)
		os.RemoveAll(dst)
		return ""
	}
	return sum
}

// guestWorkerdMismatch says why a snapshot the host's workerd made can't
// be used by the guest's ("" = it can): the same binary, or both the
// pinned release (a macOS host's workerd is another platform's binary of
// the same release; `workerd --version` prints the release's date).
func guestWorkerdMismatch(hostSHA, hostVersionLine, guestVersion, guestSHA string) string {
	switch {
	case guestVersion == "" && guestSHA == "":
		return "the guest image's manifest doesn't record its workerd build"
	case guestSHA != "" && guestSHA == hostSHA:
		return ""
	case guestVersion == version.WorkerdPin && strings.Contains(hostVersionLine, version.WorkerdPinDate()):
		return ""
	}
	return fmt.Sprintf("the guest image's workerd (%s) is not this host's (%s)", guestVersion, strings.TrimSpace(hostVersionLine))
}

// workerdVersions caches `workerd --version` by binary digest.
var workerdVersions sync.Map

func workerdVersionLine(bin, digest string) string {
	if v, ok := workerdVersions.Load(digest); ok {
		return v.(string)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return ""
	}
	v := strings.TrimSpace(string(out))
	workerdVersions.Store(digest, v)
	return v
}

// linkOrCopy hard-links src to dst, or copies it across file systems.
func linkOrCopy(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o444)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
