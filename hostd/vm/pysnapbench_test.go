//go:build pysnapbench

package vm

// TestPySnapBench measures a Python Worker's cold start in a microVM with
// and without a Pyodide memory snapshot (issue #426, the measurements in
// docs/design/adr/058-python-snapshots.md). It boots the guest TW_PYSNAP_N
// times per case with an app dir that scripts/pysnap-bench/gen.py and
// vzcfg.py wrote under TW_PYSNAP_ROOT (vz.capnp: the Python worker behind
// a JavaScript front, as hostd generates it), plus the case's snapshot,
// if any, in the app dir. It logs Boot() (VM start to workerd healthy,
// which includes Pyodide's start-up), the first Python request, the guest
// workerd's RSS, and per boot source (cold, or a warm-pool VM's load) the
// time to deliver the bundle. TW_PYSNAP_CASES is
// name=cfgdir[:snapshot][@path],... (paths relative to TW_PYSNAP_ROOT).
// Skipped unless TW_PYSNAP_* and the backend's TW_VM_* are set. It is a
// manual benchmark, so it builds only with -tags pysnapbench (the release
// suites refuse a top-level skip): go test -tags pysnapbench -run
// TestPySnapBench ./hostd/vm

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/guest/proto"
	"github.com/rosskukulinski/tailworks/hostd/sandbox"
)

func TestPySnapBench(t *testing.T) {
	cases := os.Getenv("TW_PYSNAP_CASES")
	root := os.Getenv("TW_PYSNAP_ROOT")
	n := envInt("TW_PYSNAP_N")
	if cases == "" || root == "" || n <= 0 {
		t.Skip("TW_PYSNAP_CASES / TW_PYSNAP_ROOT / TW_PYSNAP_N")
	}
	b := pySnapBackend(t)
	ctx := context.Background()
	results := map[string]any{}
	bySrc := map[string][]float64{}
	injects := map[string][]float64{}
	for _, c := range strings.Split(cases, ",") {
		name, spec, _ := strings.Cut(c, "=")
		spec, probe, _ := strings.Cut(spec, "@")
		if probe == "" {
			probe = "/"
		}
		cfgdir, snap, _ := strings.Cut(spec, ":")
		app := t.TempDir()
		cp := exec.Command("sh", "-c", "cp -R m front.js vz.capnp "+app+"/", "")
		cp.Dir = filepath.Join(root, cfgdir)
		if out, err := cp.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", name, err, out)
		}
		args := []string{"serve", "vz.capnp", "--experimental", "--pyodide-bundle-disk-cache-dir", "/usr/share/tailworks/pyodide"}
		if snap != "" {
			os.MkdirAll(filepath.Join(app, "snap"), 0o755)
			if out, err := exec.Command("cp", filepath.Join(root, snap), filepath.Join(app, "snap", "snapshot.bin")).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			args = append(args, "--python-snapshot-dir", proto.AppDir+"/snap", "--python-load-snapshot", "snapshot.bin")
		}
		var boots, firsts, totals, rss []float64
		for i := 0; i < n; i++ {
			t0 := time.Now()
			m, err := b.Boot(ctx, sandbox.Spec{ID: "pysnap", AppDir: app, WorkerdArgs: args, HealthCF: `{}`, Debug: false})
			if err != nil {
				t.Fatalf("%s: boot: %v", name, err)
			}
			info := m.Info()
			boot := info.Total
			cl := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return m.DialGuest(ctx) }}}
			t1 := time.Now()
			resp, err := cl.Get("http://guest" + probe)
			if err != nil {
				m.Kill()
				t.Fatalf("%s: %v", name, err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			first := time.Since(t1)
			if resp.StatusCode != 200 {
				m.Kill()
				t.Fatalf("%s: %d %s", name, resp.StatusCode, body)
			}
			st, _ := m.Op(ctx, proto.Msg{Op: "stats"})
			var wr int64
			if st.Stats != nil {
				wr = st.Stats.WorkerdRSSKB
			}
			inject := info.GuestStages["inject_done"] - info.GuestStages["inject_rx"]
			t.Logf("%s run %d: source %s boot %v first %v (wall %v) inject %.0fms workerd rss %d MiB", name, i, info.Source, boot, first, time.Since(t0), inject, wr/1024)
			k := name + "/" + info.Source
			boots = append(boots, float64(boot.Milliseconds()))
			firsts = append(firsts, float64(first.Milliseconds()))
			totals = append(totals, float64(boot.Milliseconds()+first.Milliseconds()))
			rss = append(rss, float64(wr/1024))
			bySrc[k] = append(bySrc[k], float64(boot.Milliseconds()+first.Milliseconds()))
			if inject > 0 {
				injects[k] = append(injects[k], inject)
			}
			m.Stop()
		}
		med := func(v []float64) float64 { s := append([]float64{}, v...); sort.Float64s(s); return s[len(s)/2] }
		results[name] = map[string]float64{"boot_ms": med(boots), "first_req_ms": med(firsts), "total_ms": med(totals), "workerd_rss_mib": med(rss)}
		t.Logf("MEDIAN %s: %v", name, results[name])
	}
	for k, v := range bySrc {
		s := append([]float64{}, v...)
		sort.Float64s(s)
		var inj float64
		if iv := injects[k]; len(iv) > 0 {
			sort.Float64s(iv)
			inj = iv[len(iv)/2]
		}
		t.Logf("BYSOURCE %s: n=%d median total %.0f ms, median inject %.0f ms", k, len(s), s[len(s)/2], inj)
	}
	bb, _ := json.MarshalIndent(results, "", "  ")
	t.Logf("%s", bb)
}
