//go:build e2edocluster

package docluster

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/netd/nettest"
)

// divisor is the cluster's unsafeTimeDivisor: the 20 s node lease becomes
// 20/divisor s, so a takeover after a kill takes seconds, not half a
// minute. Bucket stalls past the shortened bounds fence the instance, so
// the outage case measures with the divisor it runs under and reports
// both. TW_DOC_DIVISOR overrides it.
func divisor() int {
	if v := os.Getenv("TW_DOC_DIVISOR"); v != "" {
		var n int
		fmt.Sscan(v, &n)
		if n > 0 {
			return n
		}
	}
	return 4
}

// cluster is one hand-written workerd cluster config (one bucket prefix,
// a loopback cluster address) that every instance of a test runs
// unchanged: per-instance values (the HTTP socket, the data directory,
// the cluster address, the bucket endpoint, the instance's name) come from
// flags and the environment, so the config file is byte-identical, as
// cluster mode requires.
type cluster struct {
	t       *testing.T
	rf      *rustfs
	bucket  string
	prefix  string
	dir     string // config.capnp + worker.js
	workerd string
	plain   bool // no cluster section: a stock local-disk config
}

func newCluster(t *testing.T, rf *rustfs, bucket string, div int) *cluster {
	t.Helper()
	wd, err := nettest.WorkerdBinary()
	if err != nil {
		t.Fatal(err)
	}
	c := &cluster{t: t, rf: rf, bucket: bucket, prefix: "wl-" + unsafeName.ReplaceAllString(strings.ToLower(t.Name()), "-"), dir: t.TempDir(), workerd: wd}
	src, err := os.ReadFile("testdata/worker.js")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(c.dir, "worker.js"), src, 0o644)
	key := make([]byte, 32)
	rand.Read(key)
	section := fmt.Sprintf("  cluster = (bucket = %q, key = %q, address = \"127.0.0.1:0\", unsafeTimeDivisor = %d),\n",
		"s3://"+bucket+"/"+c.prefix, hex.EncodeToString(key), div)
	if div == 0 {
		c.plain = true
		section = ""
	}
	cfg := `using Workerd = import "/workerd/workerd.capnp";

const config :Workerd.Config = (
  services = [
    (name = "main", worker = .main),
    (name = "do-storage", disk = (path = "unset", writable = true)),
  ],
  sockets = [ (name = "http", address = "127.0.0.1:0", http = (), service = "main") ],
` + section + `);

const main :Workerd.Worker = (
  compatibilityDate = "2026-04-01",
  modules = [ (name = "worker.js", esModule = embed "worker.js") ],
  durableObjectNamespaces = [ (className = "Obj", uniqueKey = "tw-wl-Obj", enableSql = true) ],
  durableObjectStorage = (localDisk = "do-storage"),
  bindings = [
    (name = "OBJ", durableObjectNamespace = "Obj"),
    (name = "LOADER", workerLoader = ()),
    (name = "INSTANCE", fromEnvironment = "TW_INSTANCE"),
  ],
);
`
	os.WriteFile(filepath.Join(c.dir, "config.capnp"), []byte(cfg), 0o644)
	os.WriteFile(filepath.Join(artifactDir(t), "config.capnp"), []byte(cfg), 0o644)
	return c
}

// instance is one workerd process of the cluster.
type instance struct {
	name    string
	data    string // its own durableObjectStorage directory
	http    string // 127.0.0.1:port of its HTTP socket
	proxy   *bucketProxy
	cmd     *exec.Cmd
	log     *lockedBuf
	started time.Time
	done    chan struct{}
	exitAt  time.Time
	exitErr error
}

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
	f  *os.File
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.f.Write(p)
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// start runs an instance on data (a new empty directory if ""), with its
// own bucket proxy, and waits until its HTTP socket answers.
func (c *cluster) start(name, data string) *instance {
	t := c.t
	t.Helper()
	in := c.spawn(name, data)
	if err := in.waitReady(30 * time.Second); err != nil {
		t.Fatalf("%s: %v\n%s", name, err, in.log.String())
	}
	return in
}

// spawn starts the process without waiting for it.
func (c *cluster) spawn(name, data string) *instance {
	t := c.t
	t.Helper()
	if data == "" {
		data = t.TempDir()
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := ln.(*net.TCPListener).File()
	ln.Close()
	px := newBucketProxy(t, c.rf.addr)
	lf, _ := os.Create(filepath.Join(artifactDir(t), name+".log"))
	t.Cleanup(func() { lf.Close() })
	in := &instance{name: name, data: data, http: ln.Addr().String(), proxy: px, log: &lockedBuf{f: lf}, done: make(chan struct{})}
	args := []string{"serve", "--experimental", "--verbose", "-S", "http=3", "-d", "do-storage=" + data, filepath.Join(c.dir, "config.capnp")}
	in.cmd = exec.Command(c.workerd, args...)
	in.cmd.ExtraFiles = []*os.File{f}
	in.cmd.Stdout = in.log
	in.cmd.Stderr = in.log
	in.cmd.Env = append(os.Environ(),
		"TW_INSTANCE="+name,
		"AWS_ENDPOINT_URL=http://"+px.addr(),
		"AWS_REGION=us-east-1",
		"AWS_ACCESS_KEY_ID="+rustfsKey,
		"AWS_SECRET_ACCESS_KEY="+rustfsSecret,
	)
	in.started = time.Now()
	if err := in.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	go func() {
		in.exitErr = in.cmd.Wait()
		in.exitAt = time.Now()
		close(in.done)
	}()
	t.Cleanup(func() {
		in.kill()
		var b strings.Builder
		for _, r := range px.requests(0) {
			fmt.Fprintf(&b, "%s %-6s %-60s %3d %8s fault=%d %s\n", r.At.Format("15:04:05.000"), r.Method, r.Key, r.Status, r.Elapsed.Round(time.Microsecond), r.Fault, r.Cond)
		}
		os.WriteFile(filepath.Join(artifactDir(t), name+".bucket.log"), []byte(b.String()), 0o644)
	})
	return in
}

func (in *instance) waitReady(d time.Duration) error {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		select {
		case <-in.done:
			return fmt.Errorf("exited: %v", in.exitErr)
		default:
		}
		resp, err := http.Get("http://" + in.http + "/stateless")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("not serving after %s", d)
}

func (in *instance) exited() bool {
	select {
	case <-in.done:
		return true
	default:
		return false
	}
}

// kill is kill -9.
func (in *instance) kill() {
	if in.cmd.Process != nil && !in.exited() {
		in.cmd.Process.Signal(syscall.SIGKILL)
		<-in.done
	}
}

// term is SIGTERM (a clean stop: the instance hands its objects off).
func (in *instance) term(d time.Duration) error {
	in.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-in.done:
		return nil
	case <-time.After(d):
		return fmt.Errorf("%s still running %s after SIGTERM", in.name, d)
	}
}

// reply is one answer from the workload.
type reply struct {
	Status   int
	Instance string
	Body     map[string]any
	Raw      string
	Elapsed  time.Duration
}

var hc = &http.Client{Timeout: 30 * time.Second}

// call sends op to object name through this instance.
func (in *instance) call(name, op string, kv ...string) (reply, error) {
	q := url.Values{"name": {name}, "op": {op}}
	for i := 0; i+1 < len(kv); i += 2 {
		q.Set(kv[i], kv[i+1])
	}
	start := time.Now()
	resp, err := hc.Get("http://" + in.http + "/?" + q.Encode())
	if err != nil {
		return reply{Elapsed: time.Since(start)}, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	r := reply{Status: resp.StatusCode, Instance: resp.Header.Get("x-instance"), Raw: string(b), Elapsed: time.Since(start)}
	json.Unmarshal(b, &r.Body)
	return r, nil
}

// mustCall is call that fails the test unless the answer is 200.
func (in *instance) mustCall(t *testing.T, name, op string, kv ...string) reply {
	t.Helper()
	r, err := in.call(name, op, kv...)
	if err != nil || r.Status != 200 {
		t.Fatalf("%s %s %s %v: %v %d %s\n--- %s log ---\n%s", in.name, name, op, kv, err, r.Status, r.Raw, in.name, tail(in.log.String(), 40))
	}
	return r
}

// eventually retries op until it answers 200 (a takeover in progress
// answers errors until the old owner's lease expires).
func (in *instance) eventually(t *testing.T, d time.Duration, name, op string, kv ...string) (reply, time.Duration) {
	t.Helper()
	start := time.Now()
	var last reply
	var lastErr error
	for time.Since(start) < d {
		r, err := in.call(name, op, kv...)
		if err == nil && r.Status == 200 {
			return r, time.Since(start)
		}
		last, lastErr = r, err
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s %s %s: no 200 within %s: %v %d %s\n--- %s log ---\n%s", in.name, name, op, d, lastErr, last.Status, last.Raw, in.name, tail(in.log.String(), 40))
	return last, 0
}

func tail(s string, n int) string {
	l := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, "\n")
}
