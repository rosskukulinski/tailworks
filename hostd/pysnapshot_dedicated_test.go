package hostd_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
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

// pyDedBundle is a Python Worker on a compatibility date that selects
// dedicated snapshots. Its top level records a marker only its code holds
// and reads a var (env is readable at the top level, as on Cloudflare);
// it reports both and what its workerd restored.
func pyDedBundle(name, marker string) map[string][]byte {
	return map[string][]byte{
		"wrangler.jsonc": []byte(`{"name": "` + name + `", "main": "src/entry.py", "compatibility_date": "2025-11-02",
  "compatibility_flags": ["python_workers"], "vars": {"GREETING": "hello from env"}}`),
		"tailworks.jsonc": []byte(`{"tailnet": {"tags": ["tag:tw-wl-py"]}}`),
		"tw-bundle.json":  []byte(`{"main": "src/entry.py"}`),
		"src/entry.py": []byte(`import json

from workers import Response, WorkerEntrypoint, env

MARKER = "` + marker + `"
TOP_GREETING = str(env.GREETING)


class Default(WorkerEntrypoint):
    async def fetch(self, request):
        import _cf_internal_snapshot_info as s
        return Response(json.dumps({"marker": MARKER, "top": TOP_GREETING,
                                    "loaded": bool(s.loadedSnapshot), "baseline": bool(s.loadedBaselineSnapshot)}))
`),
	}
}

type pyDedReply struct {
	Marker   string `json:"marker"`
	Top      string `json:"top"`
	Loaded   bool   `json:"loaded"`
	Baseline bool   `json:"baseline"`
}

// TestPythonDedicatedSnapshot (#768, ADR-058 amendment): an app whose
// compatibility date selects dedicated snapshots starts from one, made at
// its deployment's first start by running its top level once:
//   - the Worker reports a restored dedicated snapshot, with the global its
//     top level computed (including an env value it read);
//   - the snapshot is in the workload's own state dir, readable by that
//     workload's sandboxed workerd only, which can't write there;
//   - workload B can't load workload A's snapshot: put in B's place, it
//     fails B's check (made for another workload), and B runs its own code;
//   - an altered snapshot is never loaded: it fails the check and is made
//     again;
//   - a redeploy drops the old deployment's snapshot, and so does undeploy.
func TestPythonDedicatedSnapshot(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("short")
	}
	pd, err := pyodide.UserDir()
	if err != nil {
		t.Skip(err)
	}
	if err := pyodide.Ensure(context.Background(), pd, ""); err != nil {
		t.Skipf("no Pyodide bundles (offline?): %v", err)
	}
	ctl, err := nettest.StartControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)
	e := hostdtest.Start(t, hostdtest.Options{Fake: fakemgmt.Config{StaticKey: nettest.DummyKey}, Ephemeral: true,
		Sandbox: hostd.SandboxAuto, InsecureSharedHost: true, PyodideDir: pd,
		Tenant: mgmtapi.Tenant{Tailnet: "a.ts.net", ControlURL: ctl.URL, MintMode: "static"}})
	marker := func() string {
		var b [8]byte
		rand.Read(b[:])
		return "tw-tenant-marker-" + hex.EncodeToString(b[:])
	}
	client, err := nettest.NewNode(context.Background(), ctl.URL, nettest.DummyKey, "ttest-client", filepath.Join(e.Dir, "client"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	hc := client.HTTPClient(60 * time.Second)
	deployFiles := func(name string, files map[string][]byte) (ip, dep string) {
		t.Helper()
		dep = e.DeployFiles(files, name)
		wl := e.WaitActive(name, dep, 120*time.Second)
		waitPeerOf(t, client, wl.IP)
		return wl.IP, dep
	}
	deploy := func(name, m string) (ip, dep string) {
		t.Helper()
		return deployFiles(name, pyDedBundle(name, m))
	}
	get := func(ip string) pyDedReply {
		t.Helper()
		var r pyDedReply
		for deadline := time.Now().Add(60 * time.Second); ; {
			resp, err := hc.Get("http://" + ip + "/")
			if err == nil {
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode == 200 && json.Unmarshal(b, &r) == nil {
					return r
				}
				err = &json.UnsupportedValueError{Str: string(b)}
			}
			if time.Now().After(deadline) {
				t.Fatalf("GET %s: %v", ip, err)
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	snaps := func(name string) []string {
		t.Helper()
		m, _ := filepath.Glob(filepath.Join(e.DataDir(), "tenants", e.TenantID, "workloads", name, "pysnap", "*", "snapshot.bin"))
		return m
	}
	profile := func(name string) string {
		for _, w := range e.Host.Status().Workloads {
			if w.Workload == name {
				return w.SandboxProfile
			}
		}
		t.Fatalf("no workload %s", name)
		return ""
	}
	want := func(r pyDedReply, m string) {
		t.Helper()
		if r.Marker != m || r.Top != "hello from env" || !r.Loaded || r.Baseline {
			t.Fatalf("got %+v, want marker %s, the top level's env read, and a restored dedicated snapshot", r, m)
		}
	}

	ma, mb := marker(), marker()
	ipA, depA := deploy("pya", ma)
	want(get(ipA), ma)
	sa := snaps("pya")
	if len(sa) != 1 || !strings.Contains(sa[0], depA) {
		t.Fatalf("A's dedicated snapshots: %v (deployment %s)", sa, depA)
	}
	if b, _ := os.ReadFile(sa[0]); !bytes.Contains(b, []byte(ma)) {
		t.Fatal("A's dedicated snapshot doesn't hold A's top-level state")
	}
	ipB, depB := deploy("pyb", mb)
	want(get(ipB), mb)
	sb := snaps("pyb")
	if len(sb) != 1 {
		t.Fatalf("B's dedicated snapshots: %v", sb)
	}

	// Only A's workerd reads A's snapshot, and it can't write next to it.
	probe := func(name, script string) error {
		cmd, err := hostd.SandboxCommand(profile(name), "/bin/sh", "-c", script)
		if err != nil {
			t.Fatal(err)
		}
		return cmd.Run()
	}
	own := filepath.Join(filepath.Dir(profile("pya")), "probe-own")
	if err := probe("pya", "echo x > "+own); err != nil {
		t.Logf("this sandbox doesn't let a shell run under the workload's profile (%v); skipping the access probes", err)
	} else {
		os.Remove(own)
		if err := probe("pya", "cat "+sa[0]+" > /dev/null"); err != nil {
			t.Fatalf("A can't read its own snapshot: %v", err)
		}
		if err := probe("pya", "echo x > "+filepath.Join(filepath.Dir(sa[0]), "probe")); err == nil {
			t.Fatal("A's sandbox lets it write its snapshot's dir")
		}
		if err := probe("pyb", "cat "+sa[0]+" > /dev/null"); err == nil {
			t.Fatal("B's sandbox lets it read A's snapshot")
		}
	}

	// B gets A's snapshot (and meta) in place of its own; A's is altered.
	// After a restart neither is loaded: B runs B's code, A its real
	// state, each from a snapshot made again.
	put := func(dst string, b []byte) {
		t.Helper()
		os.Chmod(dst, 0o600)
		if err := os.WriteFile(dst, b, 0o400); err != nil {
			t.Fatal(err)
		}
	}
	snapA, _ := os.ReadFile(sa[0])
	metaA, _ := os.ReadFile(filepath.Join(filepath.Dir(sa[0]), "meta.json"))
	put(sb[0], snapA)
	put(filepath.Join(filepath.Dir(sb[0]), "meta.json"), metaA)
	tampered := strings.Repeat("Z", len(ma))
	put(sa[0], bytes.ReplaceAll(snapA, []byte(ma), []byte(tampered)))
	e.Restart()
	ipA = e.WaitActive("pya", depA, 120*time.Second).IP
	waitPeerOf(t, client, ipA)
	want(get(ipA), ma)
	ipB = e.WaitActive("pyb", depB, 120*time.Second).IP
	waitPeerOf(t, client, ipB)
	if r := get(ipB); r.Marker != mb {
		t.Fatalf("B with A's snapshot in its place: %+v (A's marker is %s)", r, ma)
	}
	if b, _ := os.ReadFile(sb[0]); bytes.Contains(b, []byte(ma)) {
		t.Fatal("B's dir still holds A's snapshot")
	}
	if b, _ := os.ReadFile(sa[0]); bytes.Contains(b, []byte(tampered)) {
		t.Fatal("A's altered snapshot was kept")
	}

	// A redeploy drops the old deployment's snapshot.
	ma2 := marker()
	ipA, depA2 := deploy("pya", ma2)
	want(get(ipA), ma2)
	if s := snaps("pya"); len(s) != 1 || !strings.Contains(s[0], depA2) {
		t.Fatalf("after the redeploy: %v (want only deployment %s's)", s, depA2)
	}

	// Undeploy (the workload moves to another host) drops it too.
	e.StartHost("h2")
	if _, err := e.FM.MoveWorkload(e.TenantID, "pyb", "h2"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); len(snaps("pyb")) > 0; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("B's snapshot outlived its undeploy: %v", snaps("pyb"))
		}
	}

	// An app with a Python class that has a node of its own (ADR-059):
	// tenant-py's generated main module (its _tw_kill hooks) and its
	// flags (ctx.exports off) are part of the run, and it starts from its
	// dedicated snapshot too.
	mn := marker()
	files := pyDedBundle("pyn", mn)
	files["wrangler.jsonc"] = []byte(`{"name": "pyn", "main": "src/entry.py", "compatibility_date": "2025-11-02",
  "compatibility_flags": ["python_workers"], "vars": {"GREETING": "hello from env"},
  "durable_objects": {"bindings": [{"name": "AGENT", "class_name": "Agent"}]}}`)
	files["tailworks.jsonc"] = []byte(`{"tailnet": {"tags": ["tag:tw-wl-py"], "objects": {"Agent": {"tags": ["tag:tw-wl-py"]}}}}`)
	files["src/entry.py"] = append(files["src/entry.py"], []byte(`

from workers import DurableObject


class Agent(DurableObject):
    async def hello(self):
        return "hi"
`)...)
	ipN, _ := deployFiles("pyn", files)
	want(get(ipN), mn)
	if s := snaps("pyn"); len(s) != 1 {
		t.Fatalf("the node-class app's dedicated snapshots: %v", s)
	}
}
