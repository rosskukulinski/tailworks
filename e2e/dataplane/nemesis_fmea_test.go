//go:build e2edataplane

package dataplane

// The FMEA nemeses (issue #904). security/audit-2026-12/architecture.md §3
// found four failure modes with no fault injection anywhere: a host that
// loses its Tailscale control connection (row 6), a full disk on a host (row
// 8) and on mgmt (row 9), and a panic in one tenant's goroutine (row 20).
// Each test here starts a small cluster (tw-mgmt on SQLite, two tw-hostd,
// the dp workload on h1 under a client probe), injects one fault, and
// asserts the *documented* behaviour with deadlines: what the FMEA table,
// ADR-028 and docs/locks.md say happens today, not what we would like to
// happen. Results and the observed behaviour: ledger/fmea.md. Artifacts:
// results/<stamp>-fmea-<name>/ (report.json has every probe sample).
//
// `make e2e-dataplane` runs them with TestDataplane (-run TestDataplane); a
// focused scenario run (TW_DP_SCENARIO set) skips them. One at a time:
//
//	go test -tags e2edataplane -count=1 -v -timeout 25m -run TestDataplaneFMEA ./e2e/dataplane/
//
// New package-level names here start with fmea, so parallel loop branches
// don't collide on them.

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/e2e/cliflow"
	"github.com/rosskukulinski/tailworks/hostd"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/mgmt"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	_ "modernc.org/sqlite" // mgmt's store: the WAL truncation and quick_check of the ENOSPC nemesis
)

// fmeaRestartDelay is the service manager's delay before it restarts a
// hostd that exited with a failure: RestartSec=2 (cmd/tw/service.go) and
// ThrottleInterval 2 (cmd/tw/service_launchd.go). The panic nemesis waits
// this long before it restarts the crashed host, as the service manager would.
const fmeaRestartDelay = 2 * time.Second

// fmeaOpts configures one nemesis's cluster.
type fmeaOpts struct {
	name string // results dir suffix
	// hostArgs adds tw-hostd flags; a flag repeated after startHost's own
	// value wins (the standard flag package keeps the last one).
	hostArgs func(id string) []string
	// mgmtStateDir, when set, is where mgmt keeps its state (its SQLite
	// store): <work>/mgmt becomes a symlink to it.
	mgmtStateDir string
	// tenants is how many tenants to create besides the one that owns dp.
	tenants int
	// tenantFields adds fields to tenant i's create request (two tenants on
	// one tailnet need distinct owner tags and name prefixes: mgmt/teams.go).
	tenantFields func(i int) map[string]any
	// beforeHosts runs once mgmt and the tenants are up, before any host starts.
	beforeHosts func(r *fmeaRig)
}

// fmeaRig is one nemesis's cluster: mgmt, h1 and h2, a client node, the dp
// workload active on h1, and the results so far.
type fmeaRig struct {
	t       *testing.T
	name    string
	c       *cluster
	ctl     *nettest.Control
	work    string
	rdir    string
	cli     *http.Client // the client node (fmea-cli) on the tailnet
	bundle  string       // dp, base64 tar
	tiny    string       // tiny (a stateless one-route workload), base64 tar
	dep     deployment   // dp on h1
	tenants []string     // [0] owns dp
	res     []result
}

func fmeaStart(t *testing.T, o fmeaOpts) *fmeaRig {
	t.Helper()
	if s := os.Getenv("TW_DP_SCENARIO"); s != "" {
		t.Skipf("TW_DP_SCENARIO=%s is a focused scenario run; the FMEA nemeses run with it unset", s)
	}
	if m := os.Getenv("TW_DP_MGMT"); m != "" && m != "sqlite" {
		t.Skipf("TW_DP_MGMT=%s: the FMEA nemeses run mgmt on SQLite", m)
	}
	wd, err := nettest.WorkerdBinary()
	if err != nil {
		t.Skip(err)
	}
	if !hostdtest.HasNode() {
		t.Skip("node not available (needed to bundle the app)")
	}
	root, _ := filepath.Abs("results")
	rdir := filepath.Join(root, fmt.Sprintf("%s-fmea-%s", time.Now().UTC().Format("20060102T150405Z"), o.name))
	if err := os.MkdirAll(rdir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Logf("artifacts: %s", rdir)
	work, err := hostdtest.ShortDir("tw-fmea-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(work) })
	pids, err := os.OpenFile(filepath.Join(rdir, "pids"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pids.Close() })
	ctl, err := nettest.StartControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)

	// twtestpanic compiles netd's panic hook in (inert without
	// TW_TEST_PANIC_TENANT); twtestclock is what every dataplane build uses.
	c := &cluster{t: t, bin: cliflow.BuildBinariesTags(t, "twtestclock,twtestpanic"), dir: rdir, work: work, ctl: ctl, tsURL: fmeaFakeTS(t).URL,
		sock: filepath.Join(work, "mgmt.sock"), workerd: wd, hosts: []string{"h1", "h2"},
		proxies: map[string]*sockProxy{}, pids: pids, procs: map[string]*proc{}, stopped: map[string]bool{},
		hostArgs: o.hostArgs}
	t.Cleanup(c.stopAll)
	c.hc = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", c.sock)
	}}}
	if o.mgmtStateDir != "" {
		if err := os.MkdirAll(o.mgmtStateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(o.mgmtStateDir, filepath.Join(work, "mgmt")); err != nil {
			t.Fatal(err)
		}
	}
	r := &fmeaRig{t: t, name: o.name, c: c, ctl: ctl, work: work, rdir: rdir}

	// The client node joins while mgmt starts.
	var cliNode *nettest.Node
	var cliErr error
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		cliNode, cliErr = nettest.NewNode(context.Background(), ctl.URL, nettest.DummyKey, "fmea-cli", filepath.Join(work, "fmea-cli"))
	}()
	keyFile := filepath.Join(work, "api.env")
	cliflow.WriteFakeOAuthFile(t, keyFile)
	c.startMgmt(true)
	for i := 0; i <= o.tenants; i++ {
		var tn struct{ TenantID string }
		req := map[string]any{"tailnet": nettest.MagicDNSDomain, "controlURL": ctl.URL, "mintMode": "oauth", "oauthClientFile": keyFile}
		if o.tenantFields != nil {
			for k, v := range o.tenantFields(i) {
				req[k] = v
			}
		}
		c.must("POST", "/v1/tenants", req, &tn)
		r.tenants = append(r.tenants, tn.TenantID)
	}
	c.tenantID = r.tenants[0]
	if o.beforeHosts != nil {
		o.beforeHosts(r)
	}
	for _, id := range c.hosts {
		c.proxies[id] = startProxy(t, filepath.Join(work, id+"-mgmt.sock"), c.sock)
		c.startHost(id)
	}
	c.waitHostsLive(c.hosts...)
	<-joined
	if cliErr != nil {
		t.Fatal(cliErr)
	}
	t.Cleanup(func() { cliNode.Close() })
	r.cli = cliNode.HTTPClient(5 * time.Second)

	app, _ := filepath.Abs(filepath.Join("testdata", "dp"))
	files, err := hostdtest.Build(app, nil) // REC keeps wrangler.jsonc's default: Pulse is never started here
	if err != nil {
		t.Fatal(err)
	}
	r.bundle = base64.StdEncoding.EncodeToString(hostdtest.MustTar(files))
	r.tiny = fmeaTinyBundle(t, filepath.Join(work, "tiny"))

	d, st, b, err := c.deploy(r.bundle, "h1", false, false)
	if err != nil || st != 202 {
		c.dumpLogs()
		t.Fatalf("deploy dp: %d %s %v", st, b, err)
	}
	if d, err = c.waitActive(d.DeploymentID, 120*time.Second); err != nil {
		c.dumpLogs()
		t.Fatal(err)
	}
	r.dep = d
	if !fmeaWait(30*time.Second, 200*time.Millisecond, func() bool {
		st, err := getJSON(r.cli, r.base()+"/reg/get", nil)
		return err == nil && st == 200
	}) {
		c.dumpLogs()
		t.Fatal("dp never answered")
	}
	t.Logf("dp on %s at epoch %d (%s); tenants %v", d.Host, d.Epoch, d.Endpoint.MagicDNS, r.tenants)
	return r
}

func (r *fmeaRig) base() string { return "http://" + r.dep.Endpoint.MagicDNS }

// deployTiny posts the tiny workload for tenant tid onto host.
func (r *fmeaRig) deployTiny(tid, workload, host string, replace bool) (deployment, int, []byte, error) {
	var d deployment
	st, b, err := r.c.try("POST", "/v1/deployments", map[string]any{"tenantID": tid, "workload": workload, "bundle": r.tiny, "host": host, "replace": replace}, &d)
	return d, st, b, err
}

// finish writes report.json, logs each result and fails the test if the
// documented behaviour was not observed.
func (r *fmeaRig) finish(extra map[string]any) {
	r.t.Helper()
	rep := map[string]any{"nemesis": r.name, "results": r.res}
	for k, v := range extra {
		rep[k] = v
	}
	writeJSON(r.rdir, "report.json", rep)
	failed := false
	for _, x := range r.res {
		mark := "✓"
		if !x.Pass {
			mark, failed = "✗", true
		}
		r.t.Logf("%s %s: %s", mark, x.ID, x.Summary)
		for _, e := range x.Evidence {
			r.t.Logf("    %s", e)
		}
		for _, e := range x.Notes {
			r.t.Logf("    (note) %s", e)
		}
	}
	if failed {
		r.c.dumpLogs()
		r.t.Errorf("FMEA nemesis %s: the documented behaviour was not observed; artifacts in %s", r.name, r.rdir)
	}
}

// fmeaPolicy is the tailnet policy fmeaFakeTS serves: the harness's
// (tag:ttest for the dp fixture) plus two teams' tags, so the panic nemesis
// can run two tenants on one tailnet (mgmt/teams.go: a tag in tagOwners
// must be owned by the deploying tenant's owner tag and by no other
// tenant's on that tailnet; dp's tag:ttest is team a's, tiny's tag:ttest-b
// is team b's).
const fmeaPolicy = `{"tagOwners": {"tag:ttest": ["autogroup:admin", "tag:tw-t-a"], "tag:ttest-b": ["autogroup:admin", "tag:tw-t-b"]}}`

// fmeaFakeTS is fakeTS (harness_test.go) with fmeaPolicy as the policy.
func fmeaFakeTS(t *testing.T) *httptest.Server {
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/oauth/token" {
			json.NewEncoder(w).Encode(map[string]any{"access_token": fakeToken, "token_type": "Bearer", "expires_in": 3600})
			return
		}
		if strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") != fakeToken {
			w.WriteHeader(401)
			return
		}
		switch {
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/keys"):
			mu.Lock()
			n++
			id := fmt.Sprintf("k%06d", n)
			mu.Unlock()
			json.NewEncoder(w).Encode(map[string]any{"id": id, "key": "fake-authkey-" + id})
		case r.Method == "DELETE":
			w.WriteHeader(200)
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/acl"):
			w.Header().Set("ETag", `"p1"`)
			w.Write([]byte(fmeaPolicy))
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/devices"):
			json.NewEncoder(w).Encode(map[string]any{"devices": []any{}})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// fmeaTinyBundle builds a stateless workload with one route (GET / → {ok}),
// for creates that must not touch dp's state. Its tag is team b's
// (fmeaPolicy); a tenant without an owner tag may deploy it too.
func fmeaTinyBundle(t *testing.T, dir string) string {
	t.Helper()
	files := map[string]string{
		"tailworks.jsonc": `{"name": "tiny", "tailnet": {"tags": ["tag:ttest-b"]}}` + "\n",
		"wrangler.jsonc":  `{"name": "tiny", "main": "src/index.js", "compatibility_date": "2026-04-01"}` + "\n",
		"src/index.js":    "export default { fetch() { return Response.json({ ok: true }); } };\n",
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	built, err := hostdtest.Build(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(hostdtest.MustTar(built))
}

// fmeaWait polls cond every period until it holds or timeout passes.
func fmeaWait(timeout, every time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(every)
	}
}

func fmeaDeployment(c *cluster, id string) (deployment, error) {
	var d deployment
	st, b, err := c.try("GET", "/v1/deployments/"+id, nil, &d)
	if err != nil {
		return d, err
	}
	if st != 200 {
		return d, fmt.Errorf("deployment %s: %d %s", id, st, hostdtest.Trim(string(b), 200))
	}
	return d, nil
}

func fmeaDepState(d deployment) string { return d.Status + "/" + d.Endpoint.Status }
func fmeaActive(d deployment) bool     { return d.Status == "active" && d.Endpoint.Status == "ready" }

// fmeaHosts is each host's status at mgmt ("live" while its last heartbeat is
// within mgmt.HostLeaseTTL); nil when mgmt doesn't answer.
func fmeaHosts(c *cluster) map[string]string {
	var pg struct {
		Items []struct{ HostID, Status string }
	}
	st, _, err := c.try("GET", "/v1/hosts", nil, &pg)
	if err != nil || st != 200 {
		return nil
	}
	m := map[string]string{}
	for _, h := range pg.Items {
		m[h.HostID] = h.Status
	}
	return m
}

type fmeaHostSample struct {
	T      time.Time         `json:"t"`
	Status map[string]string `json:"status"` // nil: mgmt didn't answer
}

// fmeaHostWatch polls the hosts' status at mgmt.
type fmeaHostWatch struct {
	mu      sync.Mutex
	samples []fmeaHostSample
	stop    chan struct{}
	wg      sync.WaitGroup
}

func fmeaWatchHosts(c *cluster, every time.Duration) *fmeaHostWatch {
	w := &fmeaHostWatch{stop: make(chan struct{})}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		for {
			select {
			case <-w.stop:
				return
			case <-time.After(every):
			}
			s := fmeaHostSample{T: time.Now(), Status: fmeaHosts(c)}
			w.mu.Lock()
			w.samples = append(w.samples, s)
			w.mu.Unlock()
		}
	}()
	return w
}

func (w *fmeaHostWatch) close() { close(w.stop); w.wg.Wait() }

func (w *fmeaHostWatch) all() []fmeaHostSample {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]fmeaHostSample(nil), w.samples...)
}

func (w *fmeaHostWatch) between(from, to time.Time) []fmeaHostSample {
	var out []fmeaHostSample
	for _, s := range w.all() {
		if !s.T.Before(from) && s.T.Before(to) {
			out = append(out, s)
		}
	}
	return out
}

type fmeaSample struct {
	T      time.Time `json:"t"`
	OK     bool      `json:"ok"`
	Status int       `json:"status,omitempty"`
	V      int64     `json:"v,omitempty"`
	Err    string    `json:"err,omitempty"`
}

// fmeaProbe calls dp's Reg counter from the client node every period
// (/reg/incr: a Durable Object write; /reg/get: a read) and keeps every
// answer. One request at a time, so the samples are in send order.
type fmeaProbe struct {
	cli     *http.Client
	url     string
	incr    bool
	mu      sync.Mutex
	samples []fmeaSample
	stop    chan struct{}
	wg      sync.WaitGroup
}

func fmeaStartProbe(cli *http.Client, base string, incr bool, every time.Duration) *fmeaProbe {
	p := &fmeaProbe{cli: cli, url: base + "/reg/get", incr: incr, stop: make(chan struct{})}
	if incr {
		p.url = base + "/reg/incr"
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		n := 0
		for {
			select {
			case <-p.stop:
				return
			case <-time.After(every):
			}
			n++
			u := p.url
			if incr {
				u += fmt.Sprintf("?op=fmea-%d", n)
			}
			var out struct {
				V int64 `json:"v"`
			}
			t := time.Now()
			st, err := getJSON(p.cli, u, &out)
			s := fmeaSample{T: t, OK: err == nil, Status: st, V: out.V}
			if err != nil {
				s.Err = hostdtest.Trim(err.Error(), 160)
			}
			p.mu.Lock()
			p.samples = append(p.samples, s)
			p.mu.Unlock()
		}
	}()
	return p
}

func (p *fmeaProbe) close() { close(p.stop); p.wg.Wait() }

func (p *fmeaProbe) all() []fmeaSample {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]fmeaSample(nil), p.samples...)
}

// fmeaWindow sums up a probe's samples in [from, to).
type fmeaWindow struct {
	OK, Fail  int
	Codes     map[string]int // HTTP status, or "transport" (no answer)
	FirstFail time.Time      // the first failure
	FailRun   time.Time      // the first failure that the next sample repeats (not a lone blip)
	MaxGap    time.Duration  // the longest stretch without a success, from the window start or the previous success
	MinV      int64          // -1: no success
	MaxV      int64          // the highest acknowledged counter value
	Monotonic bool           // the counter never went backwards across the successes
	Errs      []string       // the first few distinct errors
}

func fmeaSummarize(samples []fmeaSample, from, to time.Time) fmeaWindow {
	w := fmeaWindow{Codes: map[string]int{}, Monotonic: true, MinV: -1}
	lastOK := from
	seen := map[string]bool{}
	prevV := int64(-1)
	var in []fmeaSample
	for _, s := range samples {
		if !s.T.Before(from) && s.T.Before(to) {
			in = append(in, s)
		}
	}
	for i, s := range in {
		if s.OK {
			w.OK++
			if gap := s.T.Sub(lastOK); gap > w.MaxGap {
				w.MaxGap = gap
			}
			lastOK = s.T
			if s.V < prevV {
				w.Monotonic = false
			}
			prevV = s.V
			if w.MinV < 0 || s.V < w.MinV {
				w.MinV = s.V
			}
			if s.V > w.MaxV {
				w.MaxV = s.V
			}
			continue
		}
		w.Fail++
		if w.FirstFail.IsZero() {
			w.FirstFail = s.T
		}
		if w.FailRun.IsZero() && i+1 < len(in) && !in[i+1].OK {
			w.FailRun = s.T
		}
		code := "transport"
		if s.Status != 0 {
			code = fmt.Sprint(s.Status)
		}
		w.Codes[code]++
		if !seen[s.Err] && len(w.Errs) < 4 {
			seen[s.Err] = true
			w.Errs = append(w.Errs, code+": "+s.Err)
		}
	}
	if gap := to.Sub(lastOK); gap > w.MaxGap {
		w.MaxGap = gap
	}
	return w
}

func (w fmeaWindow) String() string {
	return fmt.Sprintf("%d ok, %d failed %v, longest gap %.1fs, counter %d→%d", w.OK, w.Fail, w.Codes, w.MaxGap.Seconds(), w.MinV, w.MaxV)
}

// fmeaLogLines returns up to n lines of <name>.log that contain needle.
func fmeaLogLines(c *cluster, name, needle string, n int) []string {
	b, _ := os.ReadFile(filepath.Join(c.dir, name+".log"))
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, needle) {
			out = append(out, hostdtest.Trim(l, 240))
			if len(out) == n {
				break
			}
		}
	}
	return out
}

func fmeaLogCount(c *cluster, name, needle string) int {
	b, _ := os.ReadFile(filepath.Join(c.dir, name+".log"))
	return strings.Count(string(b), needle)
}

// fmeaWorkerds are the workerd processes under host's hostd.
func fmeaWorkerds(c *cluster, host string) []int {
	var out []int
	for _, k := range descendants(c.pid(host)) {
		if strings.Contains(comm(k), "workerd") {
			out = append(out, k)
		}
	}
	return out
}

// fmeaAlive reports whether the harness's process name is still running.
func fmeaAlive(c *cluster, name string) bool {
	pid := c.pid(name)
	return pid != 0 && syscall.Kill(pid, 0) == nil
}

// fmeaWaitExit waits for the harness's process name to exit on its own and
// returns its exit code.
func fmeaWaitExit(c *cluster, name string, timeout time.Duration) (code int, exited bool) {
	c.mu.Lock()
	p := c.procs[name]
	c.mu.Unlock()
	if p == nil {
		return -1, false
	}
	select {
	case <-p.done:
		return p.cmd.ProcessState.ExitCode(), true
	case <-time.After(timeout):
		return -1, false
	}
}

// fmeaTinyFS mounts a small filesystem of sizeMiB and returns its mount
// point, or skips the test. macOS mounts a sparse HFS+ disk image (hdiutil,
// no root needed); Linux a tmpfs, as root or through passwordless sudo (the
// nightly runners have it). The t.Cleanup unmounts it after the cluster
// has stopped (cleanups run last-in first-out, so call this before
// fmeaStart).
func fmeaTinyFS(t *testing.T, sizeMiB int) string {
	t.Helper()
	dir, err := hostdtest.ShortDir("tw-fmea-fs-")
	if err != nil {
		t.Fatal(err)
	}
	mnt := filepath.Join(dir, "mnt")
	if err := os.MkdirAll(mnt, 0o700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		if b, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", strings.Join(args, " "), err, b)
		}
	}
	switch runtime.GOOS {
	case "darwin":
		if _, err := exec.LookPath("hdiutil"); err != nil {
			t.Skip("ENOSPC nemesis: no hdiutil on this macOS")
		}
		img := filepath.Join(dir, "disk.sparseimage")
		run("hdiutil", "create", "-size", fmt.Sprintf("%dm", sizeMiB), "-fs", "HFS+", "-volname", "twfmea", "-type", "SPARSE", "-quiet", img)
		run("hdiutil", "attach", "-nobrowse", "-noverify", "-noautoopen", "-quiet", "-mountpoint", mnt, img)
		t.Cleanup(func() {
			exec.Command("hdiutil", "detach", "-force", "-quiet", mnt).Run()
			os.RemoveAll(dir)
		})
	case "linux":
		var sudo []string
		if os.Geteuid() != 0 {
			if exec.Command("sudo", "-n", "true").Run() != nil {
				t.Skip("ENOSPC nemesis on linux needs a tmpfs mount: run as root or with passwordless sudo")
			}
			sudo = []string{"sudo", "-n"}
		}
		run(append(sudo, "mount", "-t", "tmpfs", "-o", fmt.Sprintf("size=%dm,mode=0700,uid=%d,gid=%d", sizeMiB, os.Getuid(), os.Getgid()), "tmpfs", mnt)...)
		t.Cleanup(func() {
			um := append(sudo, "umount", "-l", mnt)
			exec.Command(um[0], um[1:]...).Run()
			os.RemoveAll(dir)
		})
	default:
		t.Skipf("ENOSPC nemesis: no small-filesystem support on %s", runtime.GOOS)
	}
	return mnt
}

// fmeaFill fills the filesystem under dir until a write fails with ENOSPC
// (1 MiB, then 4 KiB, then 512 B chunks) and returns the filler file's path
// and how much it wrote. Removing the file is the heal.
func fmeaFill(dir string) (path string, written int64, err error) {
	path = filepath.Join(dir, "fmea-filler")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return path, 0, err
	}
	defer f.Close()
	buf := make([]byte, 1<<20)
	for _, chunk := range []int{1 << 20, 4096, 512} {
		for {
			n, werr := f.Write(buf[:chunk])
			written += int64(n)
			if werr == nil {
				continue
			}
			if errors.Is(werr, syscall.ENOSPC) {
				break
			}
			return path, written, werr
		}
	}
	_ = f.Sync() // fails on some full filesystems; the data is there
	return path, written, nil
}

// fmeaFreeKiB is the space available to this user under dir.
func fmeaFreeKiB(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return -1
	}
	return int64(st.Bavail) * int64(st.Bsize) / 1024
}

// fmeaTruncateWAL checkpoints mgmt's SQLite store and truncates its WAL to
// zero bytes. SQLite reuses the WAL's already-allocated space after a
// checkpoint, so on a disk filled afterwards writes keep succeeding until
// the WAL has to grow past its old size; after a TRUNCATE the very next
// write transaction has to allocate, and fails at once.
func fmeaTruncateWAL(t *testing.T, dbPath string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	deadline := time.Now().Add(15 * time.Second)
	for {
		var busy, frames, ckpt int
		err := db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &ckpt)
		if err == nil && busy == 0 {
			t.Logf("mgmt's WAL checkpointed (%d frames) and truncated", ckpt)
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("PRAGMA wal_checkpoint(TRUNCATE) on %s: busy=%d err=%v", dbPath, busy, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// fmeaQuickCheck runs PRAGMA quick_check on a SQLite store (read-only).
func fmeaQuickCheck(dbPath string) (string, error) {
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return "", err
	}
	defer db.Close()
	var s string
	err = db.QueryRow("PRAGMA quick_check").Scan(&s)
	return s, err
}

// fmeaCtlProxy is a TCP proxy in front of testcontrol for one host's nodes
// (hostd's -control-url). blackhole(true) is a control-plane blackhole
// without root: bytes stop in both directions on every open connection, and
// new connections are accepted and never answered (a SYN-dropping blackhole
// would hang the dial instead; the client sees the same silence after it).
// blackhole(false) closes every held connection, so both sides start over
// at once, as after a partition heals. DERP, STUN, mgmt and the data plane
// never go through it.
type fmeaCtlProxy struct {
	URL    string
	target string
	mu     sync.Mutex
	cond   *sync.Cond
	hole   bool
	conns  map[net.Conn]bool
}

func fmeaStartCtlProxy(t *testing.T, controlURL string) *fmeaCtlProxy {
	t.Helper()
	u, err := url.Parse(controlURL)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &fmeaCtlProxy{URL: "http://" + ln.Addr().String(), target: u.Host, conns: map[net.Conn]bool{}}
	p.cond = sync.NewCond(&p.mu)
	t.Cleanup(func() { ln.Close(); p.blackhole(false) })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go p.serve(c)
		}
	}()
	return p
}

func (p *fmeaCtlProxy) serve(c net.Conn) {
	if p.blackholed() { // accepted during the hole: held, never answered
		p.track(c, true)
		p.waitClear()
		c.Close()
		return
	}
	u, err := net.DialTimeout("tcp", p.target, 5*time.Second)
	if err != nil {
		c.Close()
		return
	}
	p.track(c, true)
	p.track(u, true)
	go p.relay(u, c)
	p.relay(c, u)
}

// relay copies src to dst; during the hole the bytes wait (the heal closes
// both ends, so nothing read in the hole is ever delivered).
func (p *fmeaCtlProxy) relay(dst, src net.Conn) {
	defer func() {
		dst.Close()
		src.Close()
		p.track(dst, false)
		p.track(src, false)
	}()
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			p.waitClear()
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func (p *fmeaCtlProxy) track(c net.Conn, on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if on {
		p.conns[c] = true
	} else {
		delete(p.conns, c)
	}
}

func (p *fmeaCtlProxy) blackholed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hole
}

func (p *fmeaCtlProxy) waitClear() {
	p.mu.Lock()
	for p.hole {
		p.cond.Wait()
	}
	p.mu.Unlock()
}

func (p *fmeaCtlProxy) blackhole(on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hole = on
	if !on {
		for c := range p.conns {
			c.Close()
		}
		p.conns = map[net.Conn]bool{}
		p.cond.Broadcast()
	}
}

// TestDataplaneFMEAControlBlackhole: FMEA §3 row 6, a host loses Tailscale
// control. h1's nodes reach testcontrol through a proxy that goes dark for
// 60 s. Documented: existing flows continue (the data plane needs no
// control; DERP is separate), the host stays live at mgmt and nothing
// fences (mgmt is a separate connection); creates stall (a new node can't
// register) and complete once control is back. After netd's JoinTimeout (2
// min) a stalled create fails with bootstrap_failed instead, which this
// nemesis's budget doesn't reach.
func TestDataplaneFMEAControlBlackhole(t *testing.T) {
	proxies := map[string]*fmeaCtlProxy{}
	r := fmeaStart(t, fmeaOpts{name: "control-blackhole",
		beforeHosts: func(r *fmeaRig) {
			for _, h := range r.c.hosts {
				proxies[h] = fmeaStartCtlProxy(t, r.ctl.URL)
			}
		},
		hostArgs: func(id string) []string { return []string{"-control-url", proxies[id].URL} },
	})
	const hole = 60 * time.Second
	pr := fmeaStartProbe(r.cli, r.base(), true, 250*time.Millisecond)
	hw := fmeaWatchHosts(r.c, 2*time.Second)
	time.Sleep(5 * time.Second) // baseline
	t0 := time.Now()
	proxies["h1"].blackhole(true)
	t.Logf("h1's control connection blackholed for %v", hole)

	// A create on the blackholed host, 15 s in.
	time.Sleep(15 * time.Second)
	cd, st, b, err := r.deployTiny(r.tenants[0], "tiny", "h1", false)
	if err != nil || st != 202 {
		r.c.dumpLogs()
		t.Fatalf("deploy tiny onto h1 during the blackhole: %d %s %v", st, b, err)
	}
	createdAt := time.Now()
	var states []string
	var last deployment
	for time.Since(t0) < hole {
		if d, err := fmeaDeployment(r.c, cd.DeploymentID); err == nil {
			last = d
			if s := fmeaDepState(d); len(states) == 0 || states[len(states)-1] != s {
				states = append(states, s)
			}
		}
		time.Sleep(2 * time.Second)
	}
	dpMid, dpErr := fmeaDeployment(r.c, r.dep.DeploymentID)
	proxies["h1"].blackhole(false)
	healed := time.Now()
	t.Logf("control back for h1 after %.1fs", healed.Sub(t0).Seconds())

	// Recovery: the stalled create completes and answers.
	cdDone, cerr := r.c.waitActive(cd.DeploymentID, 90*time.Second)
	activeAt := time.Now()
	tinyServes := cerr == nil && fmeaWait(30*time.Second, 500*time.Millisecond, func() bool {
		st, err := getJSON(r.cli, "http://"+cdDone.Endpoint.MagicDNS+"/", nil)
		return err == nil && st == 200
	})
	time.Sleep(5 * time.Second)
	pr.close()
	hw.close()
	end := time.Now()
	samples := pr.all()

	// R6-1: existing flows continue through the blackhole.
	w := fmeaSummarize(samples, t0, healed)
	res := result{ID: "R6-1", Pass: true}
	if w.OK == 0 || w.Fail*20 > w.OK+w.Fail {
		res.fail("dp flows during the blackhole: %s (want ≥ 95%% ok)", w)
	}
	if w.MaxGap > 5*time.Second {
		res.fail("dp went unanswered for %.1fs during the blackhole", w.MaxGap.Seconds())
	}
	if !w.Monotonic {
		res.fail("the Reg counter went backwards")
	}
	res.Notes = append(res.Notes, w.Errs...)
	res.Summary = "existing flows continue without control: " + w.String()
	r.res = append(r.res, res)

	// R6-2: mgmt is a separate connection: h1 stays live, dp stays active, nothing fences.
	res = result{ID: "R6-2", Pass: true}
	live, polls := 0, 0
	for _, s := range hw.between(t0, healed) {
		polls++
		switch {
		case s.Status == nil:
			res.fail("mgmt did not answer at t0+%.0fs", s.T.Sub(t0).Seconds())
		case s.Status["h1"] != "live":
			res.fail("h1 %q at mgmt at t0+%.0fs", s.Status["h1"], s.T.Sub(t0).Seconds())
		default:
			live++
		}
	}
	if dpErr != nil || !fmeaActive(dpMid) {
		res.fail("dp at the end of the blackhole: %s %v", fmeaDepState(dpMid), dpErr)
	}
	res.Summary = fmt.Sprintf("h1 live at mgmt in %d of %d polls during the blackhole; dp %s at its end", live, polls, fmeaDepState(dpMid))
	r.res = append(r.res, res)

	// R6-3: a create on the blackholed host stalls (it neither completes nor
	// fails: netd's JoinTimeout is 2 min).
	res = result{ID: "R6-3", Pass: true}
	if fmeaActive(last) {
		res.fail("the create completed during the blackhole: %s", fmeaDepState(last))
	}
	if last.Status == "failed" {
		res.fail("the create failed during the blackhole: %s", last.Error)
	}
	res.Summary = fmt.Sprintf("a deploy issued %.0fs into the blackhole was %s when it ended %.0fs later (states seen: %s)",
		createdAt.Sub(t0).Seconds(), fmeaDepState(last), healed.Sub(createdAt).Seconds(), strings.Join(states, " → "))
	res.Notes = append(res.Notes, "bootstrap_failed is what a create gets after netd's JoinTimeout (2 min), longer than this blackhole")
	r.res = append(r.res, res)

	// R6-4: recovery once control is back.
	res = result{ID: "R6-4", Pass: true}
	if cerr != nil {
		res.fail("the stalled create did not complete after control returned: %v", cerr)
	} else if !tinyServes {
		res.fail("the new workload did not answer within 30 s of becoming active")
	}
	wa := fmeaSummarize(samples, healed, end)
	if wa.OK == 0 {
		res.fail("dp did not answer after the heal: %s", wa)
	}
	res.Summary = fmt.Sprintf("the stalled create was active %.1fs after control returned; dp after the heal: %s", activeAt.Sub(healed).Seconds(), wa)
	r.res = append(r.res, res)

	r.finish(map[string]any{"blackhole": hole.String(), "samples": samples, "hosts": hw.all()})
}

// TestDataplaneFMEAHostENOSPC: FMEA §3 row 8, disk full on a host. h1's data
// and run dirs live on a small filesystem that the nemesis fills.
// Documented: the host stays live (heartbeats need no disk) and keeps
// answering reads; Durable Object writes fail inside workerd (tenant
// errors); a workerd that exits is restarted with backoff (restart.go) and
// the deployment is active again once space returns; nothing acknowledged
// is lost. SQLite's WAL reuses the space it already has after a checkpoint,
// so how soon a DO write fails depends on where its WAL is (the mgmt
// nemesis truncates mgmt's WAL first; a DO's belongs to workerd): write
// failures are recorded, not gated.
func TestDataplaneFMEAHostENOSPC(t *testing.T) {
	mnt := fmeaTinyFS(t, 64)
	r := fmeaStart(t, fmeaOpts{name: "host-enospc", hostArgs: func(id string) []string {
		if id != "h1" {
			return nil
		}
		return []string{"-data-dir", filepath.Join(mnt, "h1", "data"), "-run-dir", filepath.Join(mnt, "h1", "run")}
	}})
	wr := fmeaStartProbe(r.cli, r.base(), true, 250*time.Millisecond)
	rd := fmeaStartProbe(r.cli, r.base(), false, 500*time.Millisecond)
	hw := fmeaWatchHosts(r.c, 2*time.Second)
	time.Sleep(5 * time.Second) // baseline
	free0 := fmeaFreeKiB(mnt)
	filler, written, err := fmeaFill(mnt)
	if err != nil {
		t.Fatalf("filling %s: %v", mnt, err)
	}
	t0 := time.Now()
	t.Logf("h1's filesystem is full: %d KiB free before, %d after, %d MiB written", free0, fmeaFreeKiB(mnt), written>>20)

	// Phase 1: steady state with the disk full.
	time.Sleep(15 * time.Second)
	p1 := time.Now()

	// A deploy onto the full host.
	cd, st, b, err := r.deployTiny(r.tenants[0], "tiny", "h1", false)
	accepted := err == nil && st == 202
	var cdEnd deployment
	if accepted {
		fmeaWait(45*time.Second, time.Second, func() bool {
			d, err := fmeaDeployment(r.c, cd.DeploymentID)
			if err == nil {
				cdEnd = d
			}
			return err == nil && (fmeaActive(d) || d.Status == "failed")
		})
	}

	// Phase 2: workerd exits with the disk full; hostd restarts it.
	killed := r.c.killWorkerd("h1")
	killAt := time.Now()
	var backAt time.Time
	fmeaWait(20*time.Second, 500*time.Millisecond, func() bool {
		if st, err := getJSON(r.cli, r.base()+"/reg/get", nil); err == nil && st == 200 {
			backAt = time.Now()
			return true
		}
		return false
	})
	dMid, _ := fmeaDeployment(r.c, r.dep.DeploymentID)
	hostdAlive := fmeaAlive(r.c, "h1")

	// Heal.
	os.Remove(filler)
	healed := time.Now()
	t.Logf("space returned to h1: %d KiB free", fmeaFreeKiB(mnt))
	_, derr := r.c.waitActive(r.dep.DeploymentID, 60*time.Second)
	okAfter := fmeaWait(60*time.Second, 250*time.Millisecond, func() bool { return fmeaSummarize(wr.all(), healed, time.Now()).OK > 0 })
	recoveredAt := time.Now()
	cd2, st2, b2, err2 := r.deployTiny(r.tenants[0], "tiny", "h1", true)
	var cd2Err error
	if err2 == nil && st2 == 202 {
		_, cd2Err = r.c.waitActive(cd2.DeploymentID, 60*time.Second)
	} else {
		cd2Err = fmt.Errorf("%d %s %v", st2, hostdtest.Trim(string(b2), 200), err2)
	}
	time.Sleep(3 * time.Second)
	wr.close()
	rd.close()
	hw.close()
	end := time.Now()
	ws, rs := wr.all(), rd.all()

	// R8-1: the host stays live at mgmt and hostd stays up.
	res := result{ID: "R8-1", Pass: true}
	live, polls := 0, 0
	for _, s := range hw.between(t0, healed) {
		polls++
		if s.Status != nil && s.Status["h1"] == "live" {
			live++
		} else {
			res.fail("h1 at mgmt at t0+%.0fs: %v", s.T.Sub(t0).Seconds(), s.Status)
		}
	}
	if !hostdAlive {
		res.fail("hostd h1 is not running")
	}
	res.Summary = fmt.Sprintf("h1 live at mgmt in %d of %d polls with its disk full; hostd stayed up", live, polls)
	r.res = append(r.res, res)

	// R8-2: reads of existing Durable Object state keep working.
	w1r := fmeaSummarize(rs, t0, p1)
	res = result{ID: "R8-2", Pass: true}
	if w1r.OK == 0 || w1r.Fail*10 > w1r.OK+w1r.Fail {
		res.fail("reads with the disk full: %s (want ≥ 90%% ok)", w1r)
	}
	res.Notes = append(res.Notes, w1r.Errs...)
	res.Summary = "reads with the disk full: " + w1r.String()
	r.res = append(r.res, res)

	// R8-3: writes with the disk full, and a deploy onto it (recorded; a
	// deploy must end somewhere, not stall).
	w1w := fmeaSummarize(ws, t0, p1)
	res = result{ID: "R8-3", Pass: true}
	res.Notes = append(res.Notes, w1w.Errs...)
	switch {
	case !accepted:
		res.Notes = append(res.Notes, fmt.Sprintf("a deploy onto the full host was refused: %d %s %v", st, hostdtest.Trim(string(b), 200), err))
	case fmeaActive(cdEnd) || cdEnd.Status == "failed":
		res.Notes = append(res.Notes, fmt.Sprintf("a deploy onto the full host ended %s: %s", fmeaDepState(cdEnd), hostdtest.Trim(cdEnd.Error, 240)))
	default:
		res.fail("a deploy onto the full host neither completed nor failed within 45 s: %s %s", fmeaDepState(cdEnd), hostdtest.Trim(cdEnd.Error, 240))
	}
	res.Summary = "DO writes with the disk full: " + w1w.String() + " (recorded, not gated: whether a write fails depends on whether its WAL has to grow)"
	r.res = append(r.res, res)

	// R8-4: a workerd exit with the disk full, and recovery once space returns.
	res = result{ID: "R8-4", Pass: true}
	if derr != nil {
		res.fail("dp not active 60 s after space returned: %v", derr)
	}
	if !okAfter {
		res.fail("no DO write succeeded within 60 s of space returning")
	}
	if cd2Err != nil {
		res.fail("a deploy onto the healed host: %v", cd2Err)
	}
	back := "not back within 20 s"
	if !backAt.IsZero() {
		back = fmt.Sprintf("serving again %.1fs later, disk still full", backAt.Sub(killAt).Seconds())
	}
	res.Summary = fmt.Sprintf("%d workerd killed with the disk full: %s (mgmt saw %s); dp wrote again %.1fs after space returned; a new deploy onto h1 then succeeded",
		killed, back, fmeaDepState(dMid), recoveredAt.Sub(healed).Seconds())
	res.Notes = append(res.Notes, fmt.Sprintf("h1.log: %d lines mention \"no space left on device\", %d \"workerd restart failed\", %d \"crashloop\"",
		fmeaLogCount(r.c, "h1", "no space left on device"), fmeaLogCount(r.c, "h1", "workerd restart failed"), fmeaLogCount(r.c, "h1", "crashloop")))
	res.Notes = append(res.Notes, fmeaLogLines(r.c, "h1", "no space left on device", 3)...)
	r.res = append(r.res, res)

	// R8-5: nothing acknowledged is lost, the counter never goes backwards.
	res = result{ID: "R8-5", Pass: true}
	all := fmeaSummarize(ws, time.Time{}, end)
	if !all.Monotonic {
		res.fail("the Reg counter went backwards")
	}
	acked := fmeaSummarize(ws, time.Time{}, healed).MaxV
	var got struct {
		V int64 `json:"v"`
	}
	if _, err := getJSON(r.cli, r.base()+"/reg/get", &got); err != nil {
		res.fail("final read: %v", err)
	} else if got.V < acked {
		res.fail("final count %d < %d acknowledged before space returned", got.V, acked)
	}
	res.Summary = fmt.Sprintf("counter monotonic across the fault; %d acknowledged before the heal, %d now", acked, got.V)
	r.res = append(r.res, res)

	r.finish(map[string]any{"writes": ws, "reads": rs, "hosts": hw.all(), "fillerMiB": written >> 20})
}

// TestDataplaneFMEAMgmtENOSPC: FMEA §3 row 9, disk full on mgmt. mgmt's state
// dir (its SQLite store) is on a small filesystem; the nemesis truncates the
// store's WAL and fills the disk, so the next write transaction fails.
// Documented: writes answer a typed 5xx and reads keep working; heartbeats
// are writes (TouchHost), so the hosts fall out of liveness after
// mgmt.HostLeaseTTL and self-fence their stateful workloads after
// hostd.DefaultFenceAfter (ADR-028 §3: 30 s, under the 45 s lease); once
// space returns heartbeats succeed, the hosts are live again, the fenced
// workload is redeployed and writes work; the store is intact.
func TestDataplaneFMEAMgmtENOSPC(t *testing.T) {
	mnt := fmeaTinyFS(t, 64)
	stateDir := filepath.Join(mnt, "mgmt")
	r := fmeaStart(t, fmeaOpts{name: "mgmt-enospc", mgmtStateDir: stateDir})
	dbPath := filepath.Join(stateDir, "mgmt.db")
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("mgmt's store is not at %s: %v", dbPath, err)
	}
	// Past FenceAfter with margin, under the namespace lease: the lease is
	// still h1's when space returns.
	outage := hostd.DefaultFenceAfter + 8*time.Second
	if outage >= mgmt.NamespaceLeaseTTL {
		t.Fatalf("outage %v must stay under the %v lease", outage, mgmt.NamespaceLeaseTTL)
	}
	pr := fmeaStartProbe(r.cli, r.base(), true, 250*time.Millisecond)
	hw := fmeaWatchHosts(r.c, time.Second)
	time.Sleep(5 * time.Second) // baseline
	fmeaTruncateWAL(t, dbPath)
	filler, written, err := fmeaFill(mnt)
	if err != nil {
		t.Fatalf("filling %s: %v", mnt, err)
	}
	t0 := time.Now()
	t.Logf("mgmt's filesystem is full (%d MiB written, %d KiB free) for %v", written>>20, fmeaFreeKiB(mnt), outage)

	// A write and a read during the outage.
	time.Sleep(3 * time.Second)
	_, wst, wb, werr := r.deployTiny(r.tenants[0], "tiny", "h2", false)
	var wcode struct {
		Code string `json:"code"`
	}
	json.Unmarshal(wb, &wcode)
	rdep, rerr := fmeaDeployment(r.c, r.dep.DeploymentID)
	time.Sleep(time.Until(t0.Add(mgmt.HostLeaseTTL + 5*time.Second)))
	hostsLate := fmeaHosts(r.c)
	time.Sleep(time.Until(t0.Add(outage)))
	mgmtAlive := fmeaAlive(r.c, "mgmt")
	fenceLines := fmeaLogCount(r.c, "h1", "self-fencing stateful workloads")

	// Heal.
	os.Remove(filler)
	healed := time.Now()
	t.Logf("space returned to mgmt: %d KiB free", fmeaFreeKiB(mnt))
	liveAgain := fmeaWait(15*time.Second, 500*time.Millisecond, func() bool {
		s := fmeaHosts(r.c)
		return s != nil && s["h1"] == "live" && s["h2"] == "live"
	})
	liveAt := time.Now()
	dAfter, derr := r.c.waitActive(r.dep.DeploymentID, 60*time.Second)
	okAfter := fmeaWait(60*time.Second, 250*time.Millisecond, func() bool { return fmeaSummarize(pr.all(), healed, time.Now()).OK > 0 })
	servingAt := time.Now()
	cd, st, b, err := r.deployTiny(r.tenants[0], "tiny", "h2", false)
	var cdErr error
	if err == nil && st == 202 {
		_, cdErr = r.c.waitActive(cd.DeploymentID, 60*time.Second)
	} else {
		cdErr = fmt.Errorf("%d %s %v", st, hostdtest.Trim(string(b), 200), err)
	}
	time.Sleep(3 * time.Second)
	pr.close()
	hw.close()
	end := time.Now()
	samples := pr.all()
	qc, qcErr := fmeaQuickCheck(dbPath)

	// R9-1: writes fail with a typed 5xx; reads keep working.
	res := result{ID: "R9-1", Pass: true}
	switch {
	case werr != nil:
		res.fail("a write during the outage got no answer: %v", werr)
	case wst/100 != 5:
		res.fail("a write during the outage answered %d %s (want a 5xx: SQLite can't append to its WAL)", wst, hostdtest.Trim(string(wb), 200))
	case wcode.Code == "":
		res.fail("the write's %d answer carries no error code: %s", wst, hostdtest.Trim(string(wb), 200))
	}
	if rerr != nil || rdep.DeploymentID != r.dep.DeploymentID {
		res.fail("a read during the outage: %v", rerr)
	}
	res.Summary = fmt.Sprintf("a deploy with the disk full → %d %s; a read → ok", wst, wcode.Code)
	res.Evidence = append(res.Evidence, hostdtest.Trim(string(wb), 240))
	r.res = append(r.res, res)

	// R9-2: heartbeats are writes: the hosts fall out of liveness within HostLeaseTTL.
	res = result{ID: "R9-2", Pass: true}
	if hostsLate == nil {
		res.fail("mgmt did not answer GET /v1/hosts during the outage")
	}
	for _, h := range r.c.hosts {
		if hostsLate != nil && hostsLate[h] == "live" {
			res.fail("%s still live at mgmt %v into the outage", h, mgmt.HostLeaseTTL+5*time.Second)
		}
	}
	var notLiveAt time.Time
	for _, s := range hw.between(t0, healed) {
		if s.Status != nil && s.Status["h1"] != "live" && s.Status["h2"] != "live" {
			notLiveAt = s.T
			break
		}
	}
	res.Summary = fmt.Sprintf("hosts %v at mgmt %v into the outage; both non-live from t0+%.1fs (HostLeaseTTL %v)", hostsLate, mgmt.HostLeaseTTL+5*time.Second, notLiveAt.Sub(t0).Seconds(), mgmt.HostLeaseTTL)
	r.res = append(r.res, res)

	// R9-3: the stateful workload is fenced after FenceAfter (not before, not
	// later than MaxFenceAfter), and only then do dp's flows fail. The lower
	// bound allows one heartbeat period (the last success predates the
	// fill); the upper one is the edge mgmt's TestTimingRelations keeps
	// under the namespace lease (hostd.MaxFenceAfter + mgmt.FenceMargin).
	w := fmeaSummarize(samples, t0, healed)
	res = result{ID: "R9-3", Pass: true}
	lo, hi := hostd.DefaultFenceAfter-3*time.Second, hostd.MaxFenceAfter+mgmt.FenceMargin
	switch {
	case w.FailRun.IsZero():
		res.fail("dp never stopped answering during a %v mgmt outage (fence expected after %v)", outage, hostd.DefaultFenceAfter)
	case w.FailRun.Sub(t0) < lo || w.FailRun.Sub(t0) > hi:
		res.fail("dp's flows failed from t0+%.1fs; the fence window is [%v, %v]", w.FailRun.Sub(t0).Seconds(), lo, hi)
	}
	if early := fmeaSummarize(samples, t0, t0.Add(lo)); early.Fail > 1 {
		res.fail("dp failed %d requests before the fence window: %v", early.Fail, early.Errs)
	}
	if fenceLines == 0 {
		res.fail("h1.log has no self-fencing line")
	}
	res.Summary = fmt.Sprintf("dp fenced from t0+%.1fs (FenceAfter %v, MaxFenceAfter %v); during the outage: %s", w.FailRun.Sub(t0).Seconds(), hostd.DefaultFenceAfter, hostd.MaxFenceAfter, w)
	res.Notes = append(res.Notes, w.Errs...)
	res.Notes = append(res.Notes, fmeaLogLines(r.c, "h1", "self-fencing stateful workloads", 1)...)
	r.res = append(r.res, res)

	// R9-4: recovery once space returns.
	res = result{ID: "R9-4", Pass: true}
	if !mgmtAlive {
		res.fail("mgmt exited during the outage")
	}
	if !liveAgain {
		res.fail("the hosts were not live again within 15 s of space returning")
	}
	if derr != nil {
		res.fail("dp not active 60 s after space returned: %v", derr)
	}
	if !okAfter {
		res.fail("dp did not answer within 60 s of space returning")
	}
	if cdErr != nil {
		res.fail("a deploy after the heal: %v", cdErr)
	}
	if qcErr != nil || qc != "ok" {
		res.fail("quick_check of mgmt's store: %q %v", qc, qcErr)
	}
	res.Summary = fmt.Sprintf("hosts live %.1fs after space returned, dp serving %.1fs after (epoch %d → %d), a new deploy succeeded, store quick_check %q",
		liveAt.Sub(healed).Seconds(), servingAt.Sub(healed).Seconds(), r.dep.Epoch, dAfter.Epoch, qc)
	r.res = append(r.res, res)

	// R9-5: the data plane lost nothing acknowledged.
	res = result{ID: "R9-5", Pass: true}
	all := fmeaSummarize(samples, time.Time{}, end)
	if !all.Monotonic {
		res.fail("the Reg counter went backwards")
	}
	acked := fmeaSummarize(samples, time.Time{}, healed).MaxV
	var got struct {
		V int64 `json:"v"`
	}
	if _, err := getJSON(r.cli, r.base()+"/reg/get", &got); err != nil {
		res.fail("final read: %v", err)
	} else if got.V < acked {
		res.fail("final count %d < %d acknowledged before the heal", got.V, acked)
	}
	res.Summary = fmt.Sprintf("counter monotonic across the fence; %d acknowledged before the heal, %d now", acked, got.V)
	r.res = append(r.res, res)

	r.finish(map[string]any{"outage": outage.String(), "samples": samples, "hosts": hw.all(), "fillerMiB": written >> 20})
}

// TestDataplaneFMEATenantPanic: FMEA §3 row 20, a panic in the host agent.
// Two tenants share h1; a twtestpanic build hook panics in tenant B's
// registry join goroutine when B's first object is created there. #896
// recovers panics only at goroutine roots that serve one tenant and hold no
// shared state (hostd/panicguard.go); a registry's join goroutine updates
// the tenant registry's objects and node state, so by design it has no
// recover() boundary: the process exits (Go's panic exit, status 2) and
// tenant A's workload on h1 goes down with it; the service manager restarts
// hostd (systemd Restart=on-failure, launchd KeepAlive; the harness plays
// it here), the new hostd reaps the old workerds (#432, D7) and tenant A's
// objects rejoin from saved state within the convergence window (D5, 60 s).
// In single mode (`tw up`) mgmt shares the process (docs/footprint.md) and
// would restart too; here it is a separate process.
func TestDataplaneFMEATenantPanic(t *testing.T) {
	var tenantB string
	r := fmeaStart(t, fmeaOpts{name: "tenant-panic", tenants: 1,
		// Two tenants on one tailnet: each its own owner tag and name prefix
		// (409 shared_owner_tag / name_prefix_required otherwise).
		tenantFields: func(i int) map[string]any {
			team := string(rune('a' + i))
			return map[string]any{"ownerTag": "tag:tw-t-" + team, "namePrefix": team}
		},
		beforeHosts: func(r *fmeaRig) {
			tenantB = r.tenants[1]
			r.t.Setenv("TW_TEST_PANIC_TENANT", tenantB) // the hosts inherit the test's environment (cluster.start)
		},
		// Two tenants' process-tier workloads on one host without a sandbox
		// (-sandbox none) need this; the nemesis is about process fate.
		hostArgs: func(string) []string { return []string{"-insecure-shared-host"} },
	})
	pr := fmeaStartProbe(r.cli, r.base(), true, 250*time.Millisecond)
	time.Sleep(5 * time.Second) // baseline
	oldPID := r.c.pid("h1")
	oldWorkerds := fmeaWorkerds(r.c, "h1")
	t0 := time.Now()
	cd, st, b, err := r.deployTiny(tenantB, "tiny", "h1", false)
	if err != nil || st != 202 {
		r.c.dumpLogs()
		t.Fatalf("deploy tenant B's workload onto h1: %d %s %v", st, b, err)
	}
	code, exited := fmeaWaitExit(r.c, "h1", 30*time.Second)
	exitAt := time.Now()
	panicLines := fmeaLogLines(r.c, "h1", "panic: twtestpanic", 1)

	// The service manager: restart on a non-zero exit, after its delay. The
	// hook is disarmed first; a restarted hostd re-syncs B's assignment and
	// would panic again.
	os.Unsetenv("TW_TEST_PANIC_TENANT")
	if !exited {
		r.c.stop("h1", true)
	}
	time.Sleep(fmeaRestartDelay)
	restartAt := time.Now()
	r.c.startHost("h1")
	r.c.waitHostsLive("h1")
	okAfter := fmeaWait(60*time.Second, 250*time.Millisecond, func() bool { return fmeaSummarize(pr.all(), restartAt, time.Now()).OK > 0 })
	servingAt := time.Now()
	dA, derr := r.c.waitActive(r.dep.DeploymentID, 60*time.Second)
	var orphans []int
	fmeaWait(15*time.Second, 500*time.Millisecond, func() bool {
		orphans = orphans[:0]
		for _, k := range oldWorkerds {
			if syscall.Kill(k, 0) == nil {
				orphans = append(orphans, k)
			}
		}
		return len(orphans) == 0
	})
	for _, k := range orphans {
		r.c.orphan("h1", k) // stopAll kills them
	}
	_, berr := r.c.waitActive(cd.DeploymentID, 90*time.Second)
	time.Sleep(3 * time.Second)
	pr.close()
	end := time.Now()
	samples := pr.all()

	// R20-1: today's fate: the process exits on the panic (#896).
	res := result{ID: "R20-1", Pass: true}
	switch {
	case !exited:
		res.fail("hostd h1 (pid %d) did not exit within 30 s of the panic: a recover() boundary now covers the registry join goroutine? update this nemesis and hostd/panicguard.go", oldPID)
	case code != 2:
		res.fail("hostd h1 exited with status %d (a Go panic exits 2)", code)
	}
	if len(panicLines) == 0 {
		res.fail("h1.log has no \"panic: twtestpanic\" line")
	}
	res.Summary = fmt.Sprintf("hostd h1 exited with status %d %.1fs after tenant B's create (no recover boundary on a registry join, by design: #896)", code, exitAt.Sub(t0).Seconds())
	res.Evidence = append(res.Evidence, panicLines...)
	r.res = append(r.res, res)

	// R20-2: the impact crosses tenants (FMEA row 20: every tenant's nodes
	// and workloads restart). Tenant A's node lives in the crashed process,
	// so its flows fail from the exit until the restarted hostd serves
	// again: the service manager's delay plus the restart itself.
	wd := fmeaSummarize(samples, exitAt, servingAt)
	res = result{ID: "R20-2", Pass: true}
	if wd.Fail == 0 && wd.MaxGap < fmeaRestartDelay {
		res.fail("tenant A's flows were not interrupted while hostd was down (%s): does the data plane no longer share the process's fate? update this nemesis and #896", wd)
	}
	res.Summary = fmt.Sprintf("tenant A's dp down %.1fs (exit to first answer after the restart; restart delay %s): %s", servingAt.Sub(exitAt).Seconds(), fmeaRestartDelay, wd)
	res.Notes = append(res.Notes, wd.Errs...)
	r.res = append(r.res, res)

	// R20-3: the restart brings tenant A's objects back within the convergence window.
	res = result{ID: "R20-3", Pass: true}
	if !okAfter {
		res.fail("dp did not answer within 60 s of the restart")
	}
	if derr != nil {
		res.fail("dp not active 60 s after the restart: %v", derr)
	}
	res.Summary = fmt.Sprintf("dp answered %.1fs after the restart, active at epoch %d (was %d)", servingAt.Sub(restartAt).Seconds(), dA.Epoch, r.dep.Epoch)
	r.res = append(r.res, res)

	// R20-4: no workerd outlives the crashed hostd (#432, D7).
	res = result{ID: "R20-4", Pass: true}
	if len(orphans) > 0 {
		res.fail("workerds %v of the crashed hostd still running 15 s after the restart", orphans)
	}
	res.Summary = fmt.Sprintf("%d workerds of the crashed hostd, none alive after the restart", len(oldWorkerds))
	r.res = append(r.res, res)

	// R20-5: nothing acknowledged is lost.
	res = result{ID: "R20-5", Pass: true}
	all := fmeaSummarize(samples, time.Time{}, end)
	if !all.Monotonic {
		res.fail("the Reg counter went backwards")
	}
	acked := fmeaSummarize(samples, time.Time{}, exitAt).MaxV
	var got struct {
		V int64 `json:"v"`
	}
	if _, err := getJSON(r.cli, r.base()+"/reg/get", &got); err != nil {
		res.fail("final read: %v", err)
	} else if got.V < acked {
		res.fail("final count %d < %d acknowledged before the crash", got.V, acked)
	}
	res.Summary = fmt.Sprintf("counter monotonic across the crash; %d acknowledged before it, %d now", acked, got.V)
	r.res = append(r.res, res)

	// R20-6: tenant B's deployment completes once the (disarmed) hostd re-syncs it.
	res = result{ID: "R20-6", Pass: true}
	if berr != nil {
		res.fail("tenant B's deployment after the restart: %v", berr)
	}
	res.Summary = "tenant B's deployment active after the restart"
	r.res = append(r.res, res)

	r.finish(map[string]any{"exitCode": code, "samples": samples})
}
