//go:build e2edocluster

package docluster

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// latest is the workload kv's newest deployment.
func (e *twEnv) latest() twDeployment {
	e.t.Helper()
	var pg struct{ Items []twDeployment }
	q := url.Values{"tenant": {e.tenant}, "workload": {"kv"}, "latest": {"true"}}
	if st, b := e.do("GET", "/v1/deployments?"+q.Encode(), nil, &pg); st != 200 {
		e.t.Fatalf("list deployments: %d %s", st, b)
	}
	if len(pg.Items) == 0 {
		e.t.Fatal("no deployment of kv")
	}
	return pg.Items[len(pg.Items)-1]
}

// TestAutoFailover is ADR-056 phase 3 (issue #542): with no operator
// action, mgmt moves a replicated stateful workload off a host it lost,
// once the workload's lease has expired, to a host on the same bucket
// (never to h3, which has no bucket), and the objects come back there
// with every acknowledged write.
//
//   - partition: h1 is cut off from mgmt but keeps running. It fences
//     itself (ADR-028) and hands its objects back to the bucket; it
//     isn't resumed when it reconnects.
//   - kill: h1's hostd and its workerd get SIGKILL. Nothing hands off;
//     the objects come back once workerd's node lease in the bucket runs
//     out, which it has by the time mgmt's lease expires.
//   - kill-hostd: only hostd gets SIGKILL, so its workerd (a process
//     group of its own) is orphaned, and nothing restarts hostd to reap it
//     (#509). The orphan reached the bucket only through the dead hostd's
//     proxy, so it can't renew its node lease: it leaves the cluster on
//     its own and can't hold its objects from h2.
func TestAutoFailover(t *testing.T) {
	for _, mode := range []string{"partition", "kill", "kill-hostd"} {
		t.Run(mode, func(t *testing.T) { autoFailover(t, mode) })
	}
}

func autoFailover(t *testing.T, mode string) {
	rf := startRustFS(t)
	rf.bucket(t, "failover-"+mode)
	e := newTwEnv(t, rf, "failover-"+mode)
	e.startHost("h1", false)
	e.startHost("h2", false)
	e.startHost("h3", true)
	d1, st, b := e.deploy(e.kvBundle(), "h1", false)
	if st != 202 {
		t.Fatalf("deploy to h1: %d %s", st, b)
	}
	d1 = e.waitActive(d1.DeploymentID, 90*time.Second)
	waitFor(t, e, 15*time.Second, "mgmt shows replicated", func() bool {
		r := e.deployment(d1.DeploymentID).DOReplication
		return r != nil && r.State == "replicated"
	})

	var mu sync.Mutex
	var acked []string
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Millisecond):
			}
			k := fmt.Sprintf("w%04d", i)
			if e.kvPut(d1.Endpoint.MagicDNS, "p", k, "h1") == nil {
				mu.Lock()
				acked = append(acked, k)
				mu.Unlock()
			}
		}
	}()
	waitFor(t, e, 30*time.Second, "10 writes acked on h1", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(acked) >= 10
	})

	wd := e.workerdOf("h1", "kv")
	t0 := time.Now()
	switch mode {
	case "partition":
		e.proxies["h1"].cut(true)
	case "kill":
		e.killHost("h1")
		syscall.Kill(-wd.PID, syscall.SIGKILL)
	case "kill-hostd":
		e.killHost("h1")
		t.Cleanup(func() { syscall.Kill(-wd.PID, syscall.SIGKILL) })
	}
	t.Logf("t0: h1 %s", map[string]string{"partition": "cut off from mgmt", "kill": "killed (SIGKILL, hostd and workerd)",
		"kill-hostd": fmt.Sprintf("hostd killed (SIGKILL), workerd %d orphaned", wd.PID)}[mode])
	switch {
	case mode == "kill-hostd" && e.hostdCaps().Degrade:
		// The patched workerd (degradeOnLeaseLoss, ADR-patched-workerd)
		// leaves the cluster without exiting: it stops its Durable Objects
		// and stays up, unreachable, until a restarted hostd reaps it. Its
		// log went to a pipe hostd held, so nothing here can see it leave;
		// the takeover below checks that it holds no object.
		t.Logf("orphaned workerd %d stays up without its Durable Objects (degradeOnLeaseLoss)", wd.PID)
	case mode == "kill-hostd":
		// Generous: the bound under test is that it goes at all, and
		// before mgmt's lease (45 s) lets h2 claim the objects.
		tGone := waitFor(t, e, 40*time.Second, "the orphaned workerd leaves the cluster by itself", func() bool {
			return syscall.Kill(wd.PID, 0) != nil
		})
		b, _ := os.ReadFile(wd.LogFile)
		t.Logf("orphaned workerd %d exited at t0+%.1fs; its log ends:\n%s", wd.PID, tGone.Seconds(), tail(string(b), 5))
	}

	// No deploy from here on: mgmt moves it.
	var d2 twDeployment
	waitFor(t, e, 120*time.Second, "mgmt moves kv off h1 by itself", func() bool {
		d2 = e.latest()
		return d2.DeploymentID != d1.DeploymentID
	})
	tMoved := time.Since(t0)
	close(stop)
	<-done
	if d2.Host != "h2" {
		t.Fatalf("failover went to %s, want h2 (h3 has no bucket)", d2.Host)
	}
	d2 = e.waitActive(d2.DeploymentID, 90*time.Second)
	kv, doWait := e.eventuallyDump(d2.Endpoint.MagicDNS, "p", 90*time.Second)
	if mode != "partition" && doWait > 20*time.Second {
		// By now any node lease of h1's workerd has run out (20 s after
		// its last renewal): only a workerd still renewing it holds the
		// objects this long.
		t.Fatalf("the objects answered on h2 only %.1fs after it was active: h1's workerd still held them", doWait.Seconds())
	}
	mu.Lock()
	all := append([]string(nil), acked...)
	mu.Unlock()
	missing := []string{}
	for _, k := range all {
		if kv[k] != "h1" {
			missing = append(missing, k)
		}
	}
	t.Logf("%s: mgmt moved kv to %s at t0+%.1fs (NamespaceLeaseTTL 45 s); the object answered on h2 %.2fs after it was active; %d of %d acked writes present",
		mode, d2.Host, tMoved.Seconds(), doWait.Seconds(), len(all)-len(missing), len(all))
	if len(missing) > 0 {
		t.Fatalf("acked writes missing on h2: %s", strings.Join(missing, ","))
	}
	if tMoved < 40*time.Second {
		t.Fatalf("moved at t0+%.1fs, before h1's lease could have expired", tMoved.Seconds())
	}
	if r := e.waitReplicated(d2.DeploymentID); r != "replicated" {
		t.Fatalf("kv on h2: DO storage %q, want replicated", r)
	}

	// h2 keeps serving and acking.
	if err := e.kvPut(d2.Endpoint.MagicDNS, "p", "after", "h2"); err != nil {
		t.Fatalf("write on h2 after the failover: %v", err)
	}

	if mode == "partition" {
		// h1 comes back: it is revoked, not resumed.
		e.proxies["h1"].cut(false)
		time.Sleep(10 * time.Second)
		for _, w := range e.hostStatus("h1").Workloads {
			if w.Workload == "kv" && (w.Status == "active" || w.Status == "starting") {
				t.Fatalf("h1 resumed the moved workload: %s", w.Status)
			}
		}
		if got := e.latest(); got.DeploymentID != d2.DeploymentID {
			t.Fatalf("after h1 reconnected kv moved again: %s on %s", got.DeploymentID, got.Host)
		}
		t.Logf("h1 reconnected: revoked, not resumed; kv stays on h2")
	}
}

// workerdOf is host id's workerd for workload (its PID leads its process
// group) and its log file.
func (e *twEnv) workerdOf(id, workload string) (w struct {
	PID     int
	LogFile string
}) {
	e.t.Helper()
	for _, x := range e.hostStatus(id).Workloads {
		if x.Workload == workload && x.PID > 1 {
			w.PID, w.LogFile = x.PID, x.LogFile
			return w
		}
	}
	e.t.Fatalf("no workerd of %s on %s", workload, id)
	return w
}

// waitReplicated is the deployment's DO replication state once its host
// has reported one (up to 30 s).
func (e *twEnv) waitReplicated(id string) string {
	e.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if r := e.deployment(id).DOReplication; r != nil || time.Now().After(deadline) {
			if r == nil {
				return ""
			}
			return r.State
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// killHost kills tw-hostd id and its process group with SIGKILL. Its
// workerd instances run in process groups of their own (Setpgid), so they
// survive it: kill them too (workerdOf) for a host lost without warning.
func (e *twEnv) killHost(id string) {
	e.t.Helper()
	e.mu.Lock()
	p := e.procs[id]
	delete(e.procs, id)
	e.mu.Unlock()
	if p == nil {
		e.t.Fatalf("no host %s", id)
	}
	syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	<-p.done
}
