//go:build e2edocluster

package docluster

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// TestBucketOutage is item 8: the bucket server stops answering (docker
// pause: connections stay open, nothing answers). The instance leaves the
// cluster and exits; with it goes the stateless route, which needs no
// bucket at all (Gap 1 in the design note). Measured at the real timings
// (divisor 1) and at the suite's divisor. After the bucket is back, a
// restarted instance on the same disk serves every acked write.
//
// What hostd and `tw status` show for this needs the hostd integration,
// which this suite does not have (it runs workerd directly).
func TestBucketOutage(t *testing.T) {
	divs := []int{1}
	if d := divisor(); d != 1 {
		divs = append(divs, d)
	}
	for _, div := range divs {
		t.Run(fmt.Sprintf("divisor=%d", div), func(t *testing.T) {
			outage(t, div)
		})
	}
	t.Run("hostd and tw status", func(t *testing.T) {
		t.Skip("#680 item 8, second half: needs cluster mode wired into hostd (out of scope for this suite, which runs workerd directly); the process exit measured above is what hostd will see")
	})
}

func outage(t *testing.T, div int) {
	rf := startRustFS(t)
	rf.needContainer(t)
	rf.bucket(t, "outage")
	c := newCluster(t, rf, "outage", div)
	a := c.start("a", "")
	for i := 0; i < 10; i++ {
		a.mustCall(t, "o", "put", "k", fmt.Sprintf("k%02d", i), "v", "1")
	}

	// Probe the stateless route and the object every 100 ms.
	type probe struct {
		at        time.Time
		stateless bool
		object    bool
	}
	var probes []probe
	stop := make(chan struct{})
	done := make(chan struct{})
	short := &http.Client{Timeout: 500 * time.Millisecond}
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Millisecond):
			}
			p := probe{at: time.Now()}
			if r, err := short.Get("http://" + a.http + "/stateless"); err == nil {
				p.stateless = r.StatusCode == 200
				r.Body.Close()
			}
			if r, err := short.Get(fmt.Sprintf("http://%s/?name=o&op=get&k=k00", a.http)); err == nil {
				p.object = r.StatusCode == 200
				r.Body.Close()
			}
			probes = append(probes, p)
		}
	}()
	time.Sleep(500 * time.Millisecond)

	rf.pause(t)
	paused := time.Now()
	t.Cleanup(func() { rf.unpause(t) })
	select {
	case <-a.done:
	case <-time.After(90 * time.Second):
		close(stop)
		<-done
		t.Fatalf("instance still running 90 s into a bucket outage\n%s", tail(a.log.String(), 20))
	}
	close(stop)
	<-done
	exitAfter := a.exitAt.Sub(paused)

	var lastStateless, lastObject time.Duration = -1, -1
	for _, p := range probes {
		if p.at.Before(paused) {
			continue
		}
		if p.stateless {
			lastStateless = p.at.Sub(paused)
		}
		if p.object {
			lastObject = p.at.Sub(paused)
		}
	}
	t.Logf("divisor %d: lease %s; instance exited %s into the outage (%v); last stateless 200 at %s, last object read 200 at %s",
		div, 20*time.Second/time.Duration(div), exitAfter.Round(time.Millisecond), a.exitErr, lastStateless.Round(time.Millisecond), lastObject.Round(time.Millisecond))
	t.Logf("last log lines:\n%s", tail(a.log.String(), 6))
	if a.exitErr == nil {
		t.Errorf("instance exited 0 on a bucket outage")
	}

	// Bucket back; a supervisor restarts the instance on the same disk.
	rf.unpause(t)
	b := c.start("a2", a.data)
	r, waited := b.eventually(t, 90*time.Second, "o", "dump")
	kv, _ := r.Body["kv"].(map[string]any)
	t.Logf("restarted instance on the same disk served the object %s after start, %d keys", waited.Round(time.Millisecond), len(kv))
	if len(kv) != 10 {
		t.Fatalf("after the outage %d of 10 acked writes: %v", len(kv), kv)
	}
}
