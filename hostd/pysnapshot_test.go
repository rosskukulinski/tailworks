package hostd_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/internal/pyodide"
	"github.com/rosskukulinski/tailworks/netd/nettest"
)

// pySnapBundle is a Python Worker that reports whether its workerd
// restored a baseline snapshot, plus a marker string only its code holds.
func pySnapBundle(marker string) map[string][]byte {
	return map[string][]byte{
		"wrangler.jsonc": []byte(`{"name": "pysnap", "main": "src/entry.py", "compatibility_date": "2025-11-02",
  "compatibility_flags": ["python_workers", "disable_python_dedicated_snapshot"]}`),
		"tailworks.jsonc": []byte(`{"tailnet": {"tags": ["tag:tw-wl-py"]}}`),
		"tw-bundle.json":  []byte(`{"main": "src/entry.py"}`),
		"src/entry.py": []byte(`from workers import WorkerEntrypoint, Response

MARKER = "` + marker + `"


class Default(WorkerEntrypoint):
    async def fetch(self, request):
        import _cf_internal_snapshot_info as s
        return Response(f"{MARKER} loaded={s.loadedSnapshot} baseline={s.loadedBaselineSnapshot}")
`),
	}
}

// TestPythonBaselineSnapshot (issue #426, ADR-058): on the
// process tier, hostd produces a Pyodide baseline snapshot once (under the
// sandbox) and tenant-py's workerd restores it: the Worker reports a
// restored baseline (the app opts out of dedicated snapshots with
// disable_python_dedicated_snapshot, so the baseline is its path; ADR-058
// amendment). The snapshot holds none of the app's code; the serving workerd can read it but can't
// write its directory; and a snapshot altered on disk is never loaded:
// hostd's digest check fails and it produces the same bytes again.
func TestPythonBaselineSnapshot(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("short")
	}
	shared, err := pyodide.UserDir()
	if err != nil {
		t.Skip(err)
	}
	if err := pyodide.Ensure(context.Background(), shared, ""); err != nil {
		t.Skipf("no Pyodide bundles (offline?): %v", err)
	}
	// A private bundle dir (hard links to the shared bundles), so this test
	// sees only the snapshots it caused.
	pd := t.TempDir()
	for _, b := range pyodide.Bundles {
		if err := os.Link(filepath.Join(shared, b.File), filepath.Join(pd, b.File)); err != nil {
			t.Skipf("can't link the Pyodide bundles into a temp dir: %v", err)
		}
	}
	ctl, err := nettest.StartControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)
	e := hostdtest.Start(t, hostdtest.Options{Fake: fakemgmt.Config{StaticKey: nettest.DummyKey}, Ephemeral: true,
		Sandbox: hostd.SandboxAuto, InsecureSharedHost: true, PyodideDir: pd,
		Tenant: mgmtapi.Tenant{Tailnet: "a.ts.net", ControlURL: ctl.URL, MintMode: "static"}})
	var mb [8]byte
	rand.Read(mb[:])
	marker := "tw-tenant-marker-" + hex.EncodeToString(mb[:])
	wl := e.WaitActive("pysnap", e.DeployFiles(pySnapBundle(marker), "pysnap"), 120*time.Second)

	snaps, _ := filepath.Glob(filepath.Join(pd, "snapshots", "*", "snapshot.bin"))
	if len(snaps) != 1 {
		t.Fatalf("want one baseline snapshot under %s, have %v", pd, snaps)
	}
	snap := snaps[0]
	b, err := os.ReadFile(snap)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte(marker)) || bytes.Contains(b, []byte("tw-tenant-marker")) {
		t.Fatal("the baseline snapshot holds the tenant's code")
	}
	sum, err := os.ReadFile(filepath.Join(filepath.Dir(snap), "SHA256"))
	if err != nil {
		t.Fatal(err)
	}

	client, err := nettest.NewNode(context.Background(), ctl.URL, nettest.DummyKey, "ttest-client", filepath.Join(e.Dir, "client"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	waitPeerOf(t, client, wl.IP)
	hc := client.HTTPClient(60 * time.Second)
	get := func() string {
		t.Helper()
		resp, err := hc.Get("http://" + wl.IP + "/")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("GET: %d %s", resp.StatusCode, body)
		}
		return string(body)
	}
	if got, want := get(), marker+" loaded=True baseline=True"; got != want {
		t.Fatalf("GET: %q, want %q (the baseline snapshot restored)", got, want)
	}

	// The serving workerd's sandbox: it reads the snapshot, writes nothing
	// next to it.
	var profile string
	for _, w := range e.Host.Status().Workloads {
		if w.Workload == "pysnap" {
			profile = w.SandboxProfile
		}
	}
	if profile == "" {
		t.Fatal("no sandbox profile")
	}
	probe := func(script string) error {
		cmd, err := hostd.SandboxCommand(profile, "/bin/sh", "-c", script)
		if err != nil {
			t.Fatal(err)
		}
		return cmd.Run()
	}
	own := filepath.Join(filepath.Dir(profile), "probe-own")
	if err := probe("echo x > " + own); err != nil {
		t.Logf("this sandbox doesn't let a shell run under the workload's profile (%v); skipping the write probe", err)
	} else {
		os.Remove(own)
		if err := probe("cat " + snap + " > /dev/null"); err != nil {
			t.Fatalf("the workload can't read its snapshot: %v", err)
		}
		bad := filepath.Join(filepath.Dir(snap), "probe")
		if err := probe("echo x > " + bad); err == nil {
			os.Remove(bad)
			t.Fatal("the workload's sandbox lets it write the snapshot dir")
		}
	}

	// Alter the snapshot on disk; the next instance (a redeploy) must not
	// load it: hostd's check fails, it produces it again, and the bytes
	// are the same as before (the snapshot is deterministic).
	if err := os.Chmod(snap, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(snap, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteAt([]byte("tampered"), int64(len(b)/2))
	f.Close()
	e.WaitActive("pysnap", e.DeployFiles(pySnapBundle(marker), "pysnap"), 120*time.Second)
	sum2, err := os.ReadFile(filepath.Join(filepath.Dir(snap), "SHA256"))
	if err != nil {
		t.Fatal(err)
	}
	b2, _ := os.ReadFile(snap)
	if !bytes.Equal(b2, b) || strings.TrimSpace(string(sum2)) != strings.TrimSpace(string(sum)) {
		t.Fatal("the altered snapshot was not replaced by a fresh production")
	}
	if got, want := get(), marker+" loaded=True baseline=True"; got != want {
		t.Fatalf("GET after the redeploy: %q, want %q", got, want)
	}
}
