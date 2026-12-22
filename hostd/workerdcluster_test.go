package hostd

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeWorkerd writes an executable that prints version for --version and
// carries body (the marks internal/workerdcaps looks for).
func fakeWorkerd(t *testing.T, path, version, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	sh := "#!/bin/sh\necho 'workerd " + version + "'\nexit 0\n# " + body + "\n"
	if err := os.WriteFile(path, []byte(sh), 0o755); err != nil {
		t.Fatal(err)
	}
}

const patchedMarks = "degradeOnLeaseLoss WORKERD_CLUSTER_NODE_ID"

// TestClusterWorkerdPick: a replicated workload runs bin/workerd-cluster
// only when it has both patches and is the stock workerd's version; a
// stock workerd that has them itself runs as is; anything else keeps the
// stock workerd without options (today's behaviour).
func TestClusterWorkerdPick(t *testing.T) {
	for _, tc := range []struct {
		name         string
		stock, extra string // marks in bin/workerd, bin/workerd-cluster ("-": none there)
		extraVersion string
		wantCluster  bool // runs bin/workerd-cluster
		wantDegrade  bool
		wantNodeID   bool
	}{
		{name: "stock only", stock: "", extra: "-"},
		{name: "release layout", stock: "", extra: patchedMarks, extraVersion: "2026-12-17", wantCluster: true, wantDegrade: true, wantNodeID: true},
		{name: "version mismatch", stock: "", extra: patchedMarks, extraVersion: "2026-12-08"},
		{name: "one patch only", stock: "", extra: "degradeOnLeaseLoss", extraVersion: "2026-12-17"},
		{name: "patched -workerd", stock: patchedMarks, extra: "-", wantDegrade: true, wantNodeID: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "bin")
			stock := filepath.Join(bin, "workerd")
			fakeWorkerd(t, stock, "2026-12-17", tc.stock)
			if tc.extra != "-" {
				fakeWorkerd(t, filepath.Join(bin, clusterWorkerdName), tc.extraVersion, tc.extra)
			}
			h := &Host{cfg: Config{WorkerdBin: stock}, log: slog.New(slog.DiscardHandler)}
			cw := h.clusterWorkerd()
			if got := cw.path == filepath.Join(bin, clusterWorkerdName); got != tc.wantCluster {
				t.Errorf("path = %s, want the cluster binary: %v", cw.path, tc.wantCluster)
			}
			if cw.caps.Degrade != tc.wantDegrade || cw.caps.NodeID != tc.wantNodeID {
				t.Errorf("caps = %+v", cw.caps)
			}
			// Python Workers keep the stock workerd (Pyodide snapshots).
			var degrade bool
			cp, err := h.setupClusterPatch(true, t.TempDir(), &degrade)
			if err != nil {
				t.Fatal(err)
			}
			defer cp.close()
			if cp.bin != stock {
				t.Errorf("a Python Worker runs %s", cp.bin)
			}
		})
	}
}

// TestClusterNodeID: an instance takes the workload's persisted id unless
// a live instance uses it (blue/green), and then persists a new one; the
// next instance after both are gone takes the newest.
func TestClusterNodeID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "wl")
	a, err := claimClusterNodeID(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !nodeIDRe.MatchString(a) {
		t.Fatalf("id %q is not 32 hex digits", a)
	}
	b, err := claimClusterNodeID(dir) // blue/green: a still runs
	if err != nil {
		t.Fatal(err)
	}
	if b == a {
		t.Fatal("two live instances got one id")
	}
	releaseClusterNodeID(a)
	releaseClusterNodeID(b)
	c, err := claimClusterNodeID(dir) // e.g. after a hostd restart
	if err != nil {
		t.Fatal(err)
	}
	defer releaseClusterNodeID(c)
	if c != b {
		t.Fatalf("after both stopped, got %s, want the newest %s", c, b)
	}
	st, err := os.Stat(filepath.Join(dir, clusterNodeIDFile))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("id file: %v %v", st, err)
	}
	// A damaged file gets a new id.
	if err := os.WriteFile(filepath.Join(dir, clusterNodeIDFile), []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := claimClusterNodeID(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseClusterNodeID(d)
	if !nodeIDRe.MatchString(d) || d == c {
		t.Fatalf("id after a damaged file: %q", d)
	}
	if env := (&clusterPatch{nodeID: d}).env(); len(env) != 1 || env[0] != "WORKERD_CLUSTER_NODE_ID="+d {
		t.Fatalf("env = %v", env)
	}
	if env := (*clusterPatch)(nil).env(); env != nil {
		t.Fatalf("nil patch env = %v", env)
	}
}

// TestDegradeLine: the patched workerd's degrade line is found once, with
// its reason, and a line handled before isn't found again.
func TestDegradeLine(t *testing.T) {
	dir := t.TempDir()
	inst := &instance{dir: dir, doc: &doCluster{patch: &clusterPatch{}}}
	log := filepath.Join(dir, "workerd.log")
	write := func(s string) {
		f, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString(s)
		f.Close()
	}
	write("workerd/server: listening\n")
	if _, ok := inst.degradeLine(); ok {
		t.Fatal("a degrade line in a log without one")
	}
	write(`2026-12-20T10:00:00Z ERROR workerd::cluster: leaving the cluster: its lease cannot be kept: renewal timed out; serving on without Durable Objects (degradeOnLeaseLoss). Restart the instance to rejoin.` + "\n")
	why, ok := inst.degradeLine()
	if !ok || why != "leaving the cluster: its lease cannot be kept: renewal timed out" {
		t.Fatalf("degradeLine = %q, %v", why, ok)
	}
	if _, ok := inst.degradeLine(); ok {
		t.Fatal("the same degrade line twice")
	}
	write(strings.Repeat("x", 100) + "\n")
	if _, ok := inst.degradeLine(); ok {
		t.Fatal("an old degrade line after more log")
	}
}
