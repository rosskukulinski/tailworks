package netd

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

// TestFlowCapBucket (issue #914): the per-workload token bucket on new
// internet flows, in virtual time. The burst is admitted and the next flow
// refused; the refusals are one episode, which a flow the refill admits
// doesn't end; the episode ends, with its count, once the bucket is full
// again (the flood stopped) or at the window (a flood that goes on is one
// roll-up per window).
func TestFlowCapBucket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var tb flowCapTable
		const rate, burst = 10.0, 5 // a token every 100 ms, full after 500 ms
		take := func(key string) (ok, started bool, ended *InternetFlowCap) {
			return tb.take(key, rate, burst, time.Now(), "obj-"+key, "api.example.com:443")
		}
		for i := range burst {
			if ok, started, ended := take("wl"); !ok || started || ended != nil {
				t.Fatalf("flow %d of the burst: ok=%v started=%v ended=%v", i+1, ok, started, ended)
			}
		}
		// Over the burst: refused, and the first refusal starts the episode.
		if ok, started, ended := take("wl"); ok || !started || ended != nil {
			t.Fatalf("flow %d: ok=%v started=%v ended=%v, want refused and an episode started", burst+1, ok, started, ended)
		}
		for i := range 3 {
			if ok, started, ended := take("wl"); ok || started || ended != nil {
				t.Fatalf("refusal %d: ok=%v started=%v ended=%v, want refused in the same episode", i+2, ok, started, ended)
			}
		}
		// Another workload has its own bucket.
		if ok, _, _ := take("other"); !ok {
			t.Fatal("another workload's first flow was refused")
		}
		// 100 ms refills one token: that flow is admitted, but the flood
		// isn't over (the bucket isn't full), so the episode stays open and
		// the next refusal counts in it.
		time.Sleep(100 * time.Millisecond)
		if ok, started, ended := take("wl"); !ok || started || ended != nil {
			t.Fatalf("the refilled token: ok=%v started=%v ended=%v, want admitted in the open episode", ok, started, ended)
		}
		if ok, started, ended := take("wl"); ok || started || ended != nil {
			t.Fatalf("refusal after the refilled token: ok=%v started=%v ended=%v, want the same episode", ok, started, ended)
		}
		// Quiet for burst/rate: the bucket is full, and the next flow is
		// admitted and ends the episode with its count.
		time.Sleep(500 * time.Millisecond)
		ok, started, ended := take("wl")
		if !ok || started || ended == nil {
			t.Fatalf("after the bucket refilled: ok=%v started=%v ended=%v", ok, started, ended)
		}
		if ended.Refused != 5 || ended.Key != "wl" || ended.Object != "obj-wl" || ended.Dst != "api.example.com:443" || ended.Rate != rate || ended.Burst != burst || ended.To.Sub(ended.From) != 600*time.Millisecond {
			t.Fatalf("episode = %+v", *ended)
		}
		// A flood that goes on: two flows every 100 ms (one admitted by the
		// refill, one refused) keep the bucket from filling, so the episode
		// runs to the window and is rolled up there, once.
		var starts, ends int
		for range burst {
			if _, started, _ := take("wl"); started {
				starts++
			}
		}
		var last *InternetFlowCap
		for range 601 { // a window and a step
			time.Sleep(100 * time.Millisecond)
			for range 2 {
				_, started, ended := take("wl")
				if started {
					starts++
				}
				if ended != nil {
					ends++
					last = ended
				}
			}
		}
		if ends != 1 || last == nil || last.To.Sub(last.From) < InternetFlowCapWindow {
			t.Fatalf("a flood over a window: %d episodes ended (want 1), last %+v", ends, last)
		}
		if last.Refused < 500 {
			t.Fatalf("the rolled-up episode counted %d refusals, want about 600", last.Refused)
		}
		if starts != 2 { // the flood's first refusal, and the one right after the window closed the episode
			t.Fatalf("%d episodes started, want 2", starts)
		}
	})
}

// TestFlowCapSweep: a flood that stops is reported by the sweep once the
// bucket is full again, without waiting for the workload's next flow; a
// young episode isn't; closeAll reports every open one.
func TestFlowCapSweep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var tb flowCapTable
		const rate, burst = 10.0, 5
		for range burst + 3 {
			tb.take("quiet", rate, burst, time.Now(), "o", "d:1")
		}
		if got := tb.sweepEnded(time.Now()); len(got) != 0 {
			t.Fatalf("sweep closed a young episode: %+v", got)
		}
		time.Sleep(500 * time.Millisecond) // burst/rate: full again
		got := tb.sweepEnded(time.Now())
		if len(got) != 1 || got[0].Refused != 3 || got[0].Key != "quiet" || got[0].To.Sub(got[0].From) != 500*time.Millisecond {
			t.Fatalf("sweep once the bucket is full: %+v", got)
		}
		if got := tb.sweepEnded(time.Now()); len(got) != 0 {
			t.Fatalf("sweep closed an episode twice: %+v", got)
		}
		for range burst + 1 {
			tb.take("quiet", rate, burst, time.Now(), "o", "d:1")
		}
		if got := tb.closeAll(time.Now()); len(got) != 1 || got[0].Refused != 1 {
			t.Fatalf("closeAll: %+v", got)
		}
		if got := tb.closeAll(time.Now()); len(got) != 0 {
			t.Fatalf("closeAll twice: %+v", got)
		}
	})
}

// TestFlowCapTableBounded: the table evicts idle buckets past
// maxFlowBuckets and keeps buckets with an open episode, so no refusal
// goes unreported.
func TestFlowCapTableBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var tb flowCapTable
		const rate, burst = 10.0, 2
		for range burst + 1 {
			tb.take("flooding", rate, burst, time.Now(), "o", "d:1")
		}
		for i := range maxFlowBuckets + 100 {
			tb.take(fmt.Sprintf("wl-%d", i), rate, burst, time.Now(), "o", "d:1")
		}
		tb.mu.Lock()
		n, kept := len(tb.buckets), tb.buckets["flooding"]
		tb.mu.Unlock()
		if n > maxFlowBuckets {
			t.Fatalf("%d buckets, want at most %d", n, maxFlowBuckets)
		}
		if kept == nil || kept.ep == nil || kept.ep.Refused != 1 {
			t.Fatalf("the bucket with an open episode was evicted or reset: %+v", kept)
		}
	})
}

// TestFlowCapValues: the policy's cap wins over the host's, which wins
// over the defaults; a negative rate is no cap; the burst is five seconds'
// worth unless given.
func TestFlowCapValues(t *testing.T) {
	ic := &InternetConfig{}
	if r, b := flowCapValues(ic, InternetPolicy{}); r != DefaultInternetFlowRate || b != DefaultInternetFlowRate*InternetFlowBurstFactor {
		t.Errorf("defaults: %v %v", r, b)
	}
	ic.FlowRate = 20
	if r, b := flowCapValues(ic, InternetPolicy{}); r != 20 || b != 100 {
		t.Errorf("host's: %v %v", r, b)
	}
	if r, b := flowCapValues(ic, InternetPolicy{FlowRate: 2, FlowBurst: 3}); r != 2 || b != 3 {
		t.Errorf("policy's: %v %v", r, b)
	}
	if r, b := flowCapValues(ic, InternetPolicy{FlowRate: 0.001}); r != 0.001 || b != 1 {
		t.Errorf("a tiny rate still admits one: %v %v", r, b)
	}
	if r, _ := flowCapValues(&InternetConfig{FlowRate: -1}, InternetPolicy{}); r >= 0 {
		t.Errorf("-1 should be no cap: %v", r)
	}
}
