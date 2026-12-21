//go:build e2edocluster

package docluster

import (
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"
)

// kvState is h's DO replication state of workload kv ("" if none).
func (e *twEnv) kvState(h string) (state, detail, status string) {
	for _, w := range e.hostStatus(h).Workloads {
		if w.Workload == "kv" {
			if w.DOReplication != nil {
				return w.DOReplication.State, w.DOReplication.Detail, w.Status
			}
			return "", "", w.Status
		}
	}
	return "", "", ""
}

// waitFor polls cond every 100 ms; it returns how long it took.
func waitFor(t *testing.T, e *twEnv, d time.Duration, what string, cond func() bool) time.Duration {
	t.Helper()
	start := time.Now()
	for !cond() {
		if time.Since(start) > d {
			e.dumpLogs()
			t.Fatalf("%s: not within %s", what, d)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return time.Since(start)
}

// hostdOutage is item 8's second half: the same bucket outage under a real
// tw-hostd with -do-bucket. hostd tells the exit from a crash, reports the
// workload's DO storage as bucket_unreachable (its local status, which
// `tw status` prints, and its heartbeat, which mgmt keeps for
// GET /v1/deployments/{id} and a linked `tw status`), and restarts workerd
// once the bucket answers; every acked write is there afterwards.
func hostdOutage(t *testing.T) {
	rf := startRustFS(t)
	rf.needContainer(t)
	rf.bucket(t, "hostd-outage")
	e := newTwEnv(t, rf, "hostd-outage")
	e.startHost("h1", false)
	d, st, b := e.deploy(e.kvBundle(), "h1", false)
	if st != 202 {
		t.Fatalf("deploy: %d %s", st, b)
	}
	d = e.waitActive(d.DeploymentID, 90*time.Second)
	host := d.Endpoint.MagicDNS
	waitFor(t, e, 10*time.Second, "kv replicated on h1", func() bool { s, _, _ := e.kvState("h1"); return s == "replicated" })
	_, detail, _ := e.kvState("h1")
	sb := ""
	for _, w := range e.hostStatus("h1").Workloads {
		sb = w.Sandbox
	}
	t.Logf("kv on h1: DO storage replicated to %s (sandbox %q)", detail, sb)
	for i := 0; i < 10; i++ {
		k := fmt.Sprintf("k%02d", i)
		waitFor(t, e, 30*time.Second, "put "+k, func() bool { return e.kvPut(host, "o", k, "1") == nil })
	}
	keys, _, err := rf.client("hostd-outage").list("tw/"+e.tenant+"/kv/v1/do/", 0)
	if err != nil || len(keys) == 0 {
		t.Fatalf("nothing in the bucket under the workload's prefix: %v %v", keys, err)
	}
	t.Logf("bucket: %d objects under tw/%s/kv/v1/do/", len(keys), e.tenant)
	waitFor(t, e, 15*time.Second, "mgmt shows replicated", func() bool {
		r := e.deployment(d.DeploymentID).DOReplication
		return r != nil && r.State == "replicated"
	})

	// The bucket stops answering. With the patched workerd
	// (degradeOnLeaseLoss, ADR-patched-workerd) the stateless route
	// answers throughout; with the stock one it goes down with workerd.
	degrade := e.hostdCaps().Degrade
	rf.pause(t)
	paused := time.Now()
	t.Cleanup(func() { rf.unpause(t) })
	var lastStateless time.Duration = -1
	var probes, failed int
	probe := func() {
		probes++
		if e.stateless(host) {
			lastStateless = time.Since(paused)
		} else {
			failed++
		}
	}
	took := waitFor(t, e, 90*time.Second, "hostd reports bucket_unreachable", func() bool {
		probe()
		s, _, _ := e.kvState("h1")
		return s == "bucket_unreachable"
	})
	_, detail, status := e.kvState("h1")
	t.Logf("hostd: bucket_unreachable %s into the outage (status %s, degradeOnLeaseLoss %v): %s; stateless route last answered %s in",
		took.Round(time.Millisecond), status, degrade, detail, lastStateless.Round(time.Millisecond))
	mt := waitFor(t, e, 15*time.Second, "mgmt shows bucket_unreachable", func() bool {
		r := e.deployment(d.DeploymentID).DOReplication
		return r != nil && r.State == "bucket_unreachable"
	})
	t.Logf("mgmt: GET /v1/deployments/%s shows bucket_unreachable %s after hostd did", d.DeploymentID, mt.Round(time.Millisecond))
	// Past the node lease (20 s): peers may take the objects over by now.
	for end := time.Now().Add(25 * time.Second); time.Now().Before(end); time.Sleep(250 * time.Millisecond) {
		probe()
	}
	if s, _, _ := e.kvState("h1"); s != "bucket_unreachable" {
		t.Fatalf("while the bucket is still down: %q", s)
	}
	t.Logf("stateless route: %d of %d probes failed during the outage", failed, probes)
	if degrade && failed > 0 {
		t.Errorf("with degradeOnLeaseLoss the stateless route failed %d of %d probes during the outage, want none", failed, probes)
	}

	// The bucket is back: hostd restarts workerd, which serves every acked write.
	rf.unpause(t)
	back := time.Now()
	rt := waitFor(t, e, 60*time.Second, "replicated and active again", func() bool {
		s, _, st := e.kvState("h1")
		return s == "replicated" && st == "active"
	})
	kv, waited := e.eventuallyDump(host, "o", 90*time.Second)
	t.Logf("bucket back: hostd reports replicated %s later; the object answered %s after that with %d keys",
		rt.Round(time.Millisecond), waited.Round(time.Millisecond), len(kv))
	if len(kv) != 10 {
		t.Fatalf("after the outage %d of 10 acked writes: %v", len(kv), kv)
	}
	waitFor(t, e, 15*time.Second, "mgmt shows replicated again", func() bool {
		r := e.deployment(d.DeploymentID).DOReplication
		return r != nil && r.State == "replicated"
	})
	t.Logf("outage total: %s (paused %s)", time.Since(paused).Round(time.Second), back.Sub(paused).Round(time.Second))
}

// TestPartitionFenceAgreesWithADR028 is item 4's other half: mgmt's
// lease and hostd's self-fence (ADR-028) against cluster mode's ownership
// in the bucket, with the default timings (heartbeat 3 s, FenceAfter 30 s,
// namespace lease 45 s). h1 is cut off from mgmt while it keeps the
// tailnet and the bucket, and a writer keeps writing through it. h1 fences
// itself and stops workerd with SIGTERM, which hands every object back to
// the bucket; the takeover deploy on h2 then serves the object at once,
// with every write h1 acked (the data moves with the lease, through the
// bucket), and the two hosts never both ack.
func TestPartitionFenceAgreesWithADR028(t *testing.T) {
	rf := startRustFS(t)
	rf.bucket(t, "partition-hostd")
	e := newTwEnv(t, rf, "partition-hostd")
	e.startHost("h1", false)
	e.startHost("h2", false)
	bundle := e.kvBundle()
	d1, st, b := e.deploy(bundle, "h1", false)
	if st != 202 {
		t.Fatalf("deploy to h1: %d %s", st, b)
	}
	d1 = e.waitActive(d1.DeploymentID, 90*time.Second)
	waitFor(t, e, 30*time.Second, "first write on h1", func() bool { return e.kvPut(d1.Endpoint.MagicDNS, "p", "w0000", "h1") == nil })

	type ack struct {
		k    string
		at   time.Time
		host string
	}
	var mu sync.Mutex
	var acks []ack
	target := d1.Endpoint.MagicDNS
	tag := "h1"
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 1; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Millisecond):
			}
			mu.Lock()
			h, who := target, tag
			mu.Unlock()
			k := fmt.Sprintf("w%04d", i)
			start := time.Now()
			err := e.kvPut(h, "p", k, who)
			if err == nil {
				mu.Lock()
				acks = append(acks, ack{k, time.Now(), who})
				mu.Unlock()
			} else if who == "h2" {
				t.Logf("write %s via h2 refused after %s: %v", k, time.Since(start).Round(time.Millisecond), err)
			}
		}
	}()
	defer func() {
		select {
		case <-stop:
		default:
			close(stop)
		}
		<-done
	}()
	time.Sleep(2 * time.Second)

	// ---- Partition h1 from mgmt; it keeps the tailnet and the bucket.
	t0 := time.Now()
	e.proxies["h1"].cut(true)
	t.Logf("t0: h1 cut off from mgmt")
	var d2 twDeployment
	for {
		d, st, _ := e.deploy(bundle, "h2", true)
		if st == 202 {
			d2 = d
			break
		}
		if time.Since(t0) > 90*time.Second {
			e.dumpLogs()
			t.Fatal("no takeover within 90 s")
		}
		time.Sleep(500 * time.Millisecond)
	}
	tAccepted := time.Since(t0)
	d2 = e.waitActive(d2.DeploymentID, 90*time.Second)
	// When h2's workload answers at all (its tailnet node is reachable from
	// the client): what the DO's first ack is measured against.
	waitFor(t, e, 60*time.Second, "h2's stateless route", func() bool { return e.stateless(d2.Endpoint.MagicDNS) })
	tActive := time.Now()
	// The object's first answer on h2: restored from the bucket at once,
	// since h1 handed it off when it fenced (no 20 s node lease to wait).
	_, doWait := e.eventuallyDump(d2.Endpoint.MagicDNS, "p", 60*time.Second)
	mu.Lock()
	target, tag = d2.Endpoint.MagicDNS, "h2"
	mu.Unlock()
	waitFor(t, e, 60*time.Second, "5 writes acked on h2", func() bool {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, a := range acks {
			if a.host == "h2" {
				n++
			}
		}
		return n >= 5
	})
	close(stop)
	<-done

	mu.Lock()
	var lastH1, firstH2 ack
	for _, a := range acks {
		if a.host == "h1" {
			lastH1 = a
		} else if firstH2.k == "" {
			firstH2 = a
		}
	}
	all := append([]ack(nil), acks...)
	mu.Unlock()
	rel := func(x time.Time) string { return fmt.Sprintf("t0+%.1fs", x.Sub(t0).Seconds()) }
	t.Logf("h1's last ack %s; takeover deploy accepted t0+%.1fs; h2 reachable %s; the object answered on h2 %.2fs later; h2's first ack %s",
		rel(lastH1.at), tAccepted.Seconds(), rel(tActive), doWait.Seconds(), rel(firstH2.at))

	if !lastH1.at.Before(firstH2.at) {
		t.Fatalf("two acking owners: h1 acked %s at %s, after h2's first ack at %s", lastH1.k, rel(lastH1.at), rel(firstH2.at))
	}
	if lastH1.at.Sub(t0) > 40*time.Second {
		t.Fatalf("h1 acked until %s: it didn't fence (FenceAfter 30 s)", rel(lastH1.at))
	}
	// h1 handed its objects off when it fenced, so h2 doesn't wait out a
	// node lease (20 s) before the object answers.
	if doWait > 5*time.Second {
		t.Fatalf("the object answered on h2 %.1fs after h2 did: it waited out h1's node lease (no handoff on the fence?)", doWait.Seconds())
	}
	kv, _ := e.eventuallyDump(d2.Endpoint.MagicDNS, "p", 30*time.Second)
	missing := 0
	for _, a := range all {
		if kv[a.k] != a.host {
			missing++
			t.Errorf("acked write %s (via %s) is %q on h2", a.k, a.host, kv[a.k])
		}
	}
	if kv["w0000"] != "h1" {
		t.Errorf("the first write is missing on h2: %q", kv["w0000"])
	}
	byHost := map[string]int{}
	for _, v := range kv {
		byHost[v]++
	}
	t.Logf("h2 serves %d keys (%v); all %d acked writes present: %v", len(kv), byHost, len(all), missing == 0)
	if s, _, _ := e.kvState("h1"); s != "" {
		hs := e.hostStatus("h1")
		for _, w := range hs.Workloads {
			if w.Workload == "kv" && (w.Status == "active" || w.Status == "starting") {
				t.Fatalf("h1 still runs kv after the fence: %s", w.Status)
			}
		}
	}

	// ---- h1 comes back: revoked, not resumed; h2 keeps the object.
	e.proxies["h1"].cut(false)
	time.Sleep(10 * time.Second)
	for _, w := range e.hostStatus("h1").Workloads {
		if w.Workload == "kv" && (w.Status == "active" || w.Status == "starting") {
			t.Fatalf("h1 resumed the moved workload: %s", w.Status)
		}
	}
	kv2, _ := e.eventuallyDump(d2.Endpoint.MagicDNS, "p", 30*time.Second)
	if len(kv2) != len(kv) {
		keys := make([]string, 0, len(kv2))
		for k := range kv2 {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		t.Fatalf("after h1 reconnected h2 serves %d keys, was %d: %v", len(kv2), len(kv), keys)
	}
	t.Logf("h1 reconnected: revoked, not resumed; h2 still serves all %d keys", len(kv2))
}
