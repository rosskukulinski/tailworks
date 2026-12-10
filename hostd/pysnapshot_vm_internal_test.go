package hostd

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/guest/proto"
	"github.com/rosskukulinski/tailworks/hostd/bundle"
	"github.com/rosskukulinski/tailworks/internal/pyodide"
	"github.com/rosskukulinski/tailworks/internal/version"
	"github.com/rosskukulinski/tailworks/netd/nettest"
)

// TestGuestWorkerdMismatch: a snapshot is shipped to the guest only for
// the host's own workerd build: the same binary, or both the pinned
// release.
func TestGuestWorkerdMismatch(t *testing.T) {
	pinLine := "workerd " + version.WorkerdPinDate()
	for _, c := range []struct {
		name                   string
		hostSHA, hostLine      string
		guestVersion, guestSHA string
		ok                     bool
	}{
		{"same binary", "aa", "workerd 2020-01-01", "1.20200101.1", "aa", true},
		{"both the pin", "aa", pinLine, version.WorkerdPin, "bb", true},
		{"older guest", "aa", pinLine, "1.20200101.1", "bb", false},
		{"older host", "aa", "workerd 2020-01-01", version.WorkerdPin, "bb", false},
		{"no manifest fields", "aa", pinLine, "", "", false},
		{"host version unknown", "aa", "", version.WorkerdPin, "bb", false},
	} {
		why := guestWorkerdMismatch(c.hostSHA, c.hostLine, c.guestVersion, c.guestSHA)
		if (why == "") != c.ok {
			t.Errorf("%s: %q, want ok=%v", c.name, why, c.ok)
		}
	}
}

// fakeGuestBackend is a microVM backend whose guest image has a given
// workerd build.
type fakeGuestBackend struct {
	fakeBackend
	version, sha string
}

func (b fakeGuestBackend) GuestWorkerd() (string, string, error) { return b.version, b.sha, nil }

// TestGuestPySnapshot (ADR-python-snapshots decision 5): for a Python app
// on the microVM tier, hostd puts the host-made baseline snapshot into the
// VM's bundle (the instance dir) and returns its digest for guestd to
// check, when the guest image's workerd is the host's; for another
// build, it ships nothing and the VM starts without a snapshot.
func TestGuestPySnapshot(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	wd, err := nettest.WorkerdBinary()
	if err != nil {
		t.Skip(err)
	}
	shared, err := pyodide.UserDir()
	if err != nil {
		t.Skip(err)
	}
	if err := pyodide.Ensure(context.Background(), shared, ""); err != nil {
		t.Skipf("no Pyodide bundles (offline?): %v", err)
	}
	pd := t.TempDir()
	for _, b := range pyodide.Bundles {
		if err := os.Link(filepath.Join(shared, b.File), filepath.Join(pd, b.File)); err != nil {
			t.Skipf("can't link the Pyodide bundles into a temp dir: %v", err)
		}
	}
	hostSHA, err := workerdDigest(wd)
	if err != nil {
		t.Fatal(err)
	}
	app := &bundle.App{Name: "py", Python: true, CompatDate: "2025-11-02", CompatFlags: []string{"python_workers"}}
	run := func(be fakeGuestBackend) (string, string) {
		h := &Host{log: slog.New(slog.DiscardHandler), ctx: context.Background(),
			cfg: Config{WorkerdBin: wd, PyodideDir: pd, DataDir: t.TempDir(), VM: be}}
		dir := t.TempDir()
		return h.guestPySnapshot(app, dir), filepath.Join(dir, proto.PySnapshotDir, proto.PySnapshotFile)
	}

	// The guest's workerd is the host's: the snapshot travels with its digest.
	sum, file := run(fakeGuestBackend{version: "1.0.0", sha: hostSHA})
	if sum == "" {
		t.Fatal("no snapshot for a guest with the host's workerd")
	}
	got, err := checkPySnapshot(file)
	if err != nil || got != sum {
		t.Fatalf("the bundle's snapshot: %v, digest %s, want %s", err, got, sum)
	}

	// Another build: nothing shipped.
	sum, file = run(fakeGuestBackend{version: "1.20200101.1", sha: strings.Repeat("0", 64)})
	if sum != "" {
		t.Fatalf("a snapshot for a guest with another workerd: %s", sum)
	}
	if _, err := os.Stat(filepath.Dir(file)); err == nil {
		t.Fatal("the bundle carries a snapshot the guest can't use")
	}

	// A process-tier app or a JavaScript app: nothing.
	js := *app
	js.Python = false
	h := &Host{log: slog.New(slog.DiscardHandler), ctx: context.Background(), cfg: Config{WorkerdBin: wd, PyodideDir: pd, VM: fakeGuestBackend{sha: hostSHA}}}
	if s := h.guestPySnapshot(&js, t.TempDir()); s != "" {
		t.Fatal("a snapshot for a JavaScript app")
	}
}
