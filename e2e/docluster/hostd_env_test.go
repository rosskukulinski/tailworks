//go:build e2edocluster

package docluster

// The hostd half of the suite: real tw-mgmt and tw-hostd processes on
// testcontrol + a local DERP (as e2e/locks and e2e/placement run them),
// with tw-hostd -do-bucket pointed at the RustFS fixture. Each host
// reaches mgmt through a unix-socket proxy the test can cut, so a host can
// be partitioned from mgmt while it stays on the tailnet and keeps its
// bucket.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/e2e/cliflow"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/mgmt"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	"tailscale.com/ipn/store/mem"
	"tailscale.com/tsnet"
)

const twFakeToken = "fake-api-token"

func twFakeTS(t *testing.T) *httptest.Server {
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/oauth/token" {
			json.NewEncoder(w).Encode(map[string]any{"access_token": twFakeToken, "token_type": "Bearer", "expires_in": 3600})
			return
		}
		if strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") != twFakeToken {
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
			w.Write([]byte(`{"tagOwners": {"tag:ttest": ["autogroup:admin"]}}`))
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/devices"):
			json.NewEncoder(w).Encode(map[string]any{"devices": []any{}})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// mgmtProxy forwards a unix socket to mgmt's; cut(true) drops every
// connection and refuses new ones.
type mgmtProxy struct {
	mu     sync.Mutex
	cutOff bool
	conns  map[net.Conn]bool
}

func startMgmtProxy(t *testing.T, path, target string) *mgmtProxy {
	p := &mgmtProxy{conns: map[net.Conn]bool{}}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			p.mu.Lock()
			if p.cutOff {
				p.mu.Unlock()
				c.Close()
				continue
			}
			u, err := net.Dial("unix", target)
			if err != nil {
				p.mu.Unlock()
				c.Close()
				continue
			}
			p.conns[c], p.conns[u] = true, true
			p.mu.Unlock()
			go func() { io.Copy(u, c); u.Close() }()
			go func() { io.Copy(c, u); c.Close() }()
		}
	}()
	return p
}

func (p *mgmtProxy) cut(on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cutOff = on
	if on {
		for c := range p.conns {
			c.Close()
		}
		p.conns = map[net.Conn]bool{}
	}
}

type twProc struct {
	cmd  *exec.Cmd
	done chan struct{}
}

// twEnv is mgmt, its hosts, a tailnet client and the bucket.
type twEnv struct {
	t        *testing.T
	bin, dir string
	ctl      *nettest.Control
	sock     string
	token    string
	mc       *http.Client // mgmt's API over its unix socket
	cl       *http.Client // tailnet client
	workerd  string
	tenant   string
	rf       *rustfs
	bucket   string
	credFile string
	mu       sync.Mutex
	procs    map[string]*twProc
	proxies  map[string]*mgmtProxy

	// scheme is the -do-bucket scheme: "" (s3) or "gs" (gcs_test.go).
	scheme string

	// r2Bucket: hosts started after it is set keep R2 blobs in this RustFS
	// bucket (-r2-backend s3) instead of on their own disk (stores_test.go).
	r2Bucket string
}

// newTwEnv starts mgmt and a tailnet client; hosts come from startHost.
func newTwEnv(t *testing.T, rf *rustfs, bucket string) *twEnv {
	t.Helper()
	wd, err := nettest.WorkerdBinary()
	if err != nil {
		t.Skip(err)
	}
	if !hostdtest.HasNode() {
		t.Skip("node not available (needed to bundle the app)")
	}
	dir, err := hostdtest.ShortDir("tw-dc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !t.Failed() || os.Getenv("TW_KEEP") == "" {
			os.RemoveAll(dir)
		}
	})
	ctl, err := nettest.StartControl()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)
	ts := twFakeTS(t)
	e := &twEnv{t: t, bin: cliflow.BuildBinaries(t), dir: dir, ctl: ctl, sock: filepath.Join(dir, "mgmt.sock"), workerd: wd,
		rf: rf, bucket: bucket, procs: map[string]*twProc{}, proxies: map[string]*mgmtProxy{}}
	t.Cleanup(e.stopAll)
	e.mc = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", e.sock)
	}}}
	// The bucket's credentials, as an operator gives them to tw-hostd.
	e.credFile = filepath.Join(dir, "do-bucket.env")
	os.WriteFile(e.credFile, []byte("AWS_ACCESS_KEY_ID="+rf.key+"\nAWS_SECRET_ACCESS_KEY="+rf.secret+"\n"), 0o600)

	keyFile := filepath.Join(dir, "api.env")
	cliflow.WriteFakeOAuthFile(t, keyFile)
	e.start("mgmt", "tw-mgmt", "-local-dev", "-socket", e.sock, "-host-token-file", filepath.Join(dir, "token"), "-rotate-host-token",
		"-state-dir", filepath.Join(dir, "mgmt"), "-tsapi-url", ts.URL, "-reap-interval", "1h")
	for i := 0; ; i++ {
		b, err := os.ReadFile(filepath.Join(dir, "token"))
		if _, serr := os.Stat(e.sock); err == nil && len(bytes.TrimSpace(b)) == 64 && serr == nil {
			e.token = string(bytes.TrimSpace(b))
			break
		}
		if i > 100 {
			e.dumpLogs()
			t.Fatal("mgmt did not start")
		}
		time.Sleep(100 * time.Millisecond)
	}
	var tn struct{ TenantID string }
	if st, b := e.do("POST", "/v1/tenants", map[string]any{"tailnet": nettest.MagicDNSDomain, "controlURL": ctl.URL, "mintMode": "oauth", "oauthClientFile": keyFile}, &tn); st/100 != 2 {
		t.Fatalf("tenant: %d %s", st, b)
	}
	e.tenant = tn.TenantID

	cl := &tsnet.Server{Hostname: "dc-client", ControlURL: ctl.URL, AuthKey: nettest.DummyKey, Ephemeral: true, Store: new(mem.Store),
		Dir: filepath.Join(dir, "client"), Logf: func(string, ...any) {}, UserLogf: func(string, ...any) {}}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := cl.Up(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	e.cl = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: cl.Dial}}
	return e
}

func (e *twEnv) start(name, bin string, args ...string) {
	e.t.Helper()
	lf, err := os.OpenFile(filepath.Join(e.dir, name+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		e.t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(e.bin, bin), args...)
	cmd.Stdout, cmd.Stderr = lf, lf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	p := &twProc{cmd: cmd, done: make(chan struct{})}
	go func() { cmd.Wait(); lf.Close(); close(p.done) }()
	e.mu.Lock()
	e.procs[name] = p
	e.mu.Unlock()
}

// startHost starts tw-hostd id (with the DO bucket unless noBucket),
// behind its own mgmt proxy, under the platform's process sandbox ("auto":
// Seatbelt on macOS, Landlock where the kernel has it), and waits until
// mgmt sees it live.
func (e *twEnv) startHost(id string, noBucket bool) {
	e.t.Helper()
	ps := filepath.Join(e.dir, id+"-mgmt.sock")
	if e.proxies[id] == nil {
		e.proxies[id] = startMgmtProxy(e.t, ps, e.sock)
	}
	hd := filepath.Join(e.dir, id)
	args := []string{"-local-dev", "-mgmt", "unix://" + ps, "-mgmt-token-file", filepath.Join(e.dir, "token"),
		"-host-id", id, "-data-dir", filepath.Join(hd, "data"), "-run-dir", filepath.Join(hd, "run"),
		"-control-url", e.ctl.URL, "-ephemeral", "-sandbox", "auto", "-workerd", e.workerd, "-hostname-prefix", id + "-", "-log-level", "debug"}
	if !noBucket {
		scheme := "s3"
		if e.scheme != "" {
			scheme = e.scheme
		}
		args = append(args, "-do-bucket", scheme+"://"+e.bucket+"/tw", "-do-bucket-endpoint", "http://"+e.rf.addr, "-do-bucket-credentials", e.credFile)
	}
	if e.r2Bucket != "" {
		cf := filepath.Join(e.dir, "r2.env")
		os.WriteFile(cf, []byte("TW_R2_S3_ACCESS_KEY_ID="+e.rf.key+"\nTW_R2_S3_SECRET_ACCESS_KEY="+e.rf.secret+"\n"), 0o600)
		args = append(args, "-r2-backend", "s3", "-r2-s3-endpoint", "http://"+e.rf.addr, "-r2-s3-bucket", e.r2Bucket, "-r2-s3-credentials-file", cf)
	}
	e.start(id, "tw-hostd", args...)
	for i := 0; ; i++ {
		var pg struct {
			Items []struct{ HostID, Status string }
		}
		e.do("GET", "/v1/hosts", nil, &pg)
		for _, h := range pg.Items {
			if h.HostID == id && h.Status == "live" {
				return
			}
		}
		if i > 300 {
			e.dumpLogs()
			e.t.Fatalf("host %s not live: %+v", id, pg.Items)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// stopHost stops tw-hostd id (SIGTERM, as a service manager would).
func (e *twEnv) stopHost(id string) {
	e.mu.Lock()
	p := e.procs[id]
	delete(e.procs, id)
	e.mu.Unlock()
	if p == nil {
		return
	}
	syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(20 * time.Second):
		syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
		<-p.done
	}
}

func (e *twEnv) stopAll() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range e.procs {
		syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM)
	}
	for _, p := range e.procs {
		select {
		case <-p.done:
		case <-time.After(15 * time.Second):
			syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
			<-p.done
		}
	}
}

func (e *twEnv) dumpLogs() {
	names := []string{"mgmt"}
	for id := range e.proxies {
		names = append(names, id)
	}
	for _, name := range names {
		b, _ := os.ReadFile(filepath.Join(e.dir, name+".log"))
		lines := strings.Split(string(b), "\n")
		if len(lines) > 80 {
			lines = lines[len(lines)-80:]
		}
		e.t.Logf("---- %s.log (tail)\n%s", name, strings.Join(lines, "\n"))
	}
	for id := range e.proxies {
		for _, w := range e.hostStatus(id).Workloads {
			if w.LogFile != "" {
				b, _ := os.ReadFile(w.LogFile)
				e.t.Logf("---- %s workerd.log of %s (tail)\n%s", id, w.Workload, tail(string(b), 30))
			}
		}
	}
}

func (e *twEnv) do(method, path string, body, out any) (int, []byte) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	rq, _ := http.NewRequest(method, "http://mgmt"+path, rd)
	rq.Header.Set(mgmt.HostTokenHeader, e.token)
	rq.Header.Set("content-type", "application/json")
	resp, err := e.mc.Do(rq)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode/100 == 2 {
		json.Unmarshal(b, out)
	}
	return resp.StatusCode, b
}

type twDeployment struct {
	DeploymentID, Host, Status, Error string
	Epoch                             int64
	Endpoint                          struct{ MagicDNS, Status string }
	DOReplication                     *mgmt.DOReplication
}

func (e *twEnv) deployment(id string) twDeployment {
	e.t.Helper()
	var d twDeployment
	if st, b := e.do("GET", "/v1/deployments/"+id, nil, &d); st != 200 {
		e.t.Fatalf("deployment %s: %d %s", id, st, b)
	}
	return d
}

func (e *twEnv) waitActive(id string, timeout time.Duration) twDeployment {
	e.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		d := e.deployment(id)
		if d.Status == "active" && d.Endpoint.Status == "ready" && strings.HasPrefix(d.Endpoint.MagicDNS, d.Host+"-") {
			return d
		}
		if d.Status == "failed" || time.Now().After(deadline) {
			e.dumpLogs()
			e.t.Fatalf("deployment %s: status %s endpoint %s: %s", id, d.Status, d.Endpoint.Status, d.Error)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// deploy sends the app to host; it returns the deployment once accepted
// (st 202), or the refusal.
func (e *twEnv) deploy(bundle, host string, force bool) (twDeployment, int, []byte) {
	var d twDeployment
	st, b := e.do("POST", "/v1/deployments", map[string]any{"tenantID": e.tenant, "workload": "kv", "bundle": bundle, "host": host, "forceTakeover": force}, &d)
	return d, st, b
}

// hostView is what tw status reads from hostd (hostd.StatusView, the
// fields this suite needs).
type hostView struct {
	Workloads []struct {
		Workload, Status, Error, LogFile, Sandbox string
		PID                                       int
		DOReplication                             *struct{ State, Detail string }
	}
}

func (e *twEnv) hostStatus(id string) hostView {
	sock := filepath.Join(e.dir, id, "run", "hostd.sock")
	hc := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	var v hostView
	resp, err := hc.Get("http://hostd/v1/status")
	if err != nil {
		return v
	}
	defer resp.Body.Close()
	json.NewDecoder(resp.Body).Decode(&v)
	return v
}

// kvBundle builds the suite's tailworks app: one plain SQLite Durable
// Object class (KV) and a stateless route.
func (e *twEnv) kvBundle() string {
	e.t.Helper()
	app := filepath.Join(e.dir, "app")
	os.MkdirAll(filepath.Join(app, "src"), 0o755)
	os.WriteFile(filepath.Join(app, "tailworks.jsonc"), []byte(`{"name": "kv", "tailnet": {"tags": ["tag:ttest"]}}`), 0o644)
	os.WriteFile(filepath.Join(app, "wrangler.jsonc"), []byte(`{"name": "kv", "main": "src/index.js", "compatibility_date": "2026-04-01",
  "durable_objects": {"bindings": [{"name": "KV", "class_name": "KV"}]},
  "migrations": [{"tag": "v1", "new_sqlite_classes": ["KV"]}]}`), 0o644)
	os.WriteFile(filepath.Join(app, "src", "index.js"), []byte(`import { DurableObject } from "cloudflare:workers";
export class KV extends DurableObject {
  constructor(ctx, env) {
    super(ctx, env);
    ctx.storage.sql.exec("CREATE TABLE IF NOT EXISTS kv (k TEXT PRIMARY KEY, v TEXT)");
  }
  async fetch(req) {
    const u = new URL(req.url);
    const k = u.searchParams.get("k");
    if (u.pathname === "/put") {
      this.ctx.storage.sql.exec("INSERT OR REPLACE INTO kv VALUES (?, ?)", k, u.searchParams.get("v"));
      return Response.json({ ok: true });
    }
    const rows = this.ctx.storage.sql.exec("SELECT k, v FROM kv ORDER BY k").toArray();
    return Response.json({ kv: Object.fromEntries(rows.map((r) => [r.k, r.v])) });
  }
}
export default { async fetch(req, env) {
  const u = new URL(req.url);
  if (u.pathname === "/stateless") return Response.json({ ok: true });
  const stub = env.KV.get(env.KV.idFromName(u.searchParams.get("name") || "o"));
  return stub.fetch(req);
} };`), 0o644)
	files, err := hostdtest.Build(app, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(hostdtest.MustTar(files))
}

// kvPut writes k=v to object name through the workload at host (MagicDNS):
// nil once acked (200).
func (e *twEnv) kvPut(host, name, k, v string) error {
	resp, err := e.cl.Get("http://" + host + "/put?" + url.Values{"name": {name}, "k": {k}, "v": {v}}.Encode())
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return fmt.Errorf("%d %s", resp.StatusCode, bytes.TrimSpace(b))
	}
	return nil
}

// kvDump is object name's keys, through the workload at host.
func (e *twEnv) kvDump(host, name string) (map[string]string, error) {
	resp, err := e.cl.Get("http://" + host + "/dump?" + url.Values{"name": {name}}.Encode())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%d %s", resp.StatusCode, bytes.TrimSpace(b))
	}
	var r struct{ KV map[string]string }
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	return r.KV, nil
}

// eventuallyDump retries kvDump until it answers.
func (e *twEnv) eventuallyDump(host, name string, d time.Duration) (map[string]string, time.Duration) {
	e.t.Helper()
	start := time.Now()
	var last error
	for time.Since(start) < d {
		kv, err := e.kvDump(host, name)
		if err == nil {
			return kv, time.Since(start)
		}
		last = err
		time.Sleep(100 * time.Millisecond)
	}
	e.dumpLogs()
	e.t.Fatalf("%s: object %s not readable within %s: %v", host, name, d, last)
	return nil, 0
}

// stateless reports whether the workload's stateless route answers.
func (e *twEnv) stateless(host string) bool {
	c := &http.Client{Timeout: 2 * time.Second, Transport: e.cl.Transport}
	resp, err := c.Get("http://" + host + "/stateless")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}
