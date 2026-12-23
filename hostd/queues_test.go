package hostd_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/fakemgmt"
	"github.com/rosskukulinski/tailworks/hostd/hostdtest"
	"github.com/rosskukulinski/tailworks/netd/nettest"
	"tailscale.com/tailcfg"
)

type queueRec struct {
	ID       string  `json:"id"`
	K        string  `json:"k"`
	From     string  `json:"from"`
	Attempts int     `json:"attempts"`
	Batch    int     `json:"batch"`
	Queue    string  `json:"queue"`
	At       int64   `json:"at"`
	TS       float64 `json:"ts"`
	Retried  bool    `json:"retried"`
}

// TestQueues runs Queues end to end on real workerd with the fake mgmt as
// the broker (ADR-039): workerd's own queue binding (send, sendBatch,
// metrics, delaySeconds, delivery_delay, content types, from a facet too)
// through hostd to mgmt, and hostd's push consumer running the default
// export's queue() with workerd's MessageBatch: batching by size and by
// max_batch_timeout, retry() with a delay, max_retries landing in the
// dead-letter queue, a throw retrying the batch but not an explicit ack,
// queue() creating a Durable Object (the batch's create ticket), a slow
// heartbeat cancelling a run and the batch handed back uncounted, a
// workerd crash mid-batch losing nothing, and a fenced host consuming
// nothing until it is back.
func TestQueues(t *testing.T) {
	t.Parallel()
	testQueues(t, hostdtest.BackendFake)
}

// testQueues is TestQueues against backend (realmgmt_test.go).
func testQueues(t *testing.T, backend string) {
	s := startSuiteCapsOpts(t, fakemgmt.Config{}, tailcfg.PeerCapMap{nettest.TestCap: []tailcfg.RawMessage{nettest.TestCapValue}}, onBackend(backend, func(o *hostdtest.Options) {
		// FenceAfter is short so FencedHostConsumesNothing fences quickly,
		// but well above a heartbeat round trip on a loaded runner. At 1 s
		// every slow heartbeat stopped the consumer loops (a loop stopped
		// just as its claim landed lost the claim, counted as an attempt);
		// at 3 s a stalled runner still fenced the workload now and then,
		// and its requests got 503 upstream_unavailable (#392). 5 s, as
		// for the other store suites (#598).
		o.FenceAfter, o.HeartbeatEvery = 5*time.Second, 100*time.Millisecond
		o.QueueVisibility = 3 * time.Second
	}))
	e := s.e
	dep := e.Deploy(hostdtest.Fixture("queues"), "queues", nil)
	wl := e.WaitActive("queues", dep, 60*time.Second)
	s.waitPeer(wl.IP)
	call := func(path string, kv ...string) map[string]any {
		t.Helper()
		q := url.Values{}
		for i := 0; i+1 < len(kv); i += 2 {
			q.Set(kv[i], kv[i+1])
		}
		code, m := s.getJSON("http://" + wl.IP + path + "?" + q.Encode())
		if code != 200 {
			t.Fatalf("%s %v: %d %v", path, kv, code, m)
		}
		return m
	}
	// recs is the consumer's log (nil while workerd restarts).
	recs := func() []queueRec {
		code, _, b := s.do("GET", "http://"+wl.IP+"/log", nil)
		var out struct{ Recs []queueRec }
		if code != 200 || json.Unmarshal(b, &out) != nil {
			return nil
		}
		return out.Recs
	}
	// deliveryWait bounds a wait for a delivery. It is only a failure
	// bound, not the behaviour under test: a loaded runner can take many
	// seconds for a claim, a batch and the consumer's log write (#392).
	// Where timing is the behaviour (a delay or a batch timeout), the
	// subtest checks a lower bound on the delivery's own timestamps.
	const deliveryWait = 60 * time.Second
	// wait returns the delivery of k with attempts n, waiting for it.
	wait := func(k string, n int) queueRec {
		t.Helper()
		deadline := time.Now().Add(deliveryWait)
		for {
			for _, r := range recs() {
				if r.K == k && r.Attempts == n {
					return r
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("no delivery of %s attempt %d within %v; log: %+v", k, n, deliveryWait, recs())
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	count := func(k string) int {
		n := 0
		for _, r := range recs() {
			if r.K == k {
				n++
			}
		}
		return n
	}
	ms := func() int64 { return time.Now().UnixMilli() }

	t.Run("Bindings", func(t *testing.T) {
		m := call("/env")
		if m["JOBS"] != "object" || m["OTHER"] != "undefined" || fmt.Sprint(m["keys"]) != "[]" {
			t.Fatalf("env: %v", m)
		}
	})

	t.Run("BatchBySize", func(t *testing.T) {
		call("/batch", "ks", "s1,s2,s3")
		for _, k := range []string{"s1", "s2", "s3"} {
			if r := wait(k, 1); r.Batch != 3 || r.Queue != "jobs" || r.TS == 0 {
				t.Fatalf("%s: %+v (want one batch of 3)", k, r)
			}
		}
	})

	t.Run("BatchByTimeout", func(t *testing.T) {
		st := ms()
		call("/send", "k", "t1")
		r := wait("t1", 1)
		if r.Batch != 1 || r.At-st < 900 {
			t.Fatalf("t1: %+v after %d ms (want a batch of 1 after max_batch_timeout 1 s)", r, r.At-st)
		}
	})

	t.Run("RetryWithDelay", func(t *testing.T) {
		call("/send", "k", "r1", "do", "retry-once", "rd", "2")
		first := wait("r1", 1)
		second := wait("r1", 2)
		if !first.Retried || second.At-first.At < 1800 || second.ID != first.ID {
			t.Fatalf("retry: %+v then %+v (want attempt 2 ≥ 2 s later)", first, second)
		}
	})

	t.Run("DelaySeconds", func(t *testing.T) {
		// "Not delivered before the delay" is the behaviour, so the lower
		// bound stays tight; how late it comes is only deliveryWait's.
		st := ms()
		call("/send", "k", "d1", "delay", "2")
		if r := wait("d1", 1); r.At-st < 1900 {
			t.Fatalf("delaySeconds 2 delivered after %d ms", r.At-st)
		}
		st = ms()
		call("/slow", "k", "sl1") // the SLOW binding's delivery_delay: 2
		if r := wait("sl1", 1); r.At-st < 1900 {
			t.Fatalf("delivery_delay 2 delivered after %d ms", r.At-st)
		}
	})

	t.Run("MaxRetriesDeadLetter", func(t *testing.T) {
		call("/send", "k", "f1", "do", "fail")
		wait("f1", 1)
		wait("f1", 2)
		deadline := time.Now().Add(deliveryWait)
		for {
			var peek struct {
				Messages []struct {
					Body        []byte
					ContentType string
				}
			}
			err := e.Mgmt.Do(context.Background(), "GET", "/v1/tenants/"+e.TenantID+"/queues/jobs-dlq/messages", nil, &peek)
			if err == nil && len(peek.Messages) == 1 {
				if !strings.Contains(string(peek.Messages[0].Body), `"k":"f1"`) || peek.Messages[0].ContentType != "json" {
					t.Fatalf("DLQ message: %s %s", peek.Messages[0].Body, peek.Messages[0].ContentType)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("f1 not in jobs-dlq: %v %+v", err, peek)
			}
			time.Sleep(200 * time.Millisecond)
		}
		time.Sleep(time.Second)
		if n := count("f1"); n != 2 {
			t.Fatalf("f1 delivered %d times, want 2 (max_retries 1)", n)
		}
	})

	t.Run("ThrowRetriesBatch", func(t *testing.T) {
		call("/batch", "ks", "x1,x2", "do", "throw-once")
		wait("x1", 2)
		wait("x2", 2)
	})

	t.Run("ExplicitAckSurvivesThrow", func(t *testing.T) {
		call("/send", "k", "a1", "do", "ack-explicit")
		wait("a1", 1)
		time.Sleep(3 * time.Second)
		if n := count("a1"); n != 1 {
			t.Fatalf("an explicitly acked message was delivered %d times", n)
		}
	})

	t.Run("ContentTypes", func(t *testing.T) {
		call("/types")
		for _, k := range []string{"text:hello", "bytes:1,2,3", "v8:5:two"} {
			wait(k, 1)
		}
	})

	t.Run("FromFacet", func(t *testing.T) {
		call("/do/send", "k", "fb1")
		if r := wait("fb1", 1); r.From != "facet" {
			t.Fatalf("facet send: %+v", r)
		}
	})

	t.Run("MetricsAndLimits", func(t *testing.T) {
		call("/send", "k", "m1", "delay", "30") // stays in the backlog
		m := call("/metrics")
		if n, _ := m["backlogCount"].(float64); n < 1 || m["backlogBytes"].(float64) < 1 || m["oldest"] != true {
			t.Fatalf("metrics: %v", m)
		}
		if m := call("/big"); !strings.Contains(fmt.Sprint(m["error"]), "queue_limit") {
			t.Fatalf("a 130 KB message: %v", m)
		}
	})

	t.Run("SlowHeartbeatReleasesBatch", func(t *testing.T) {
		// A heartbeat later than FenceAfter (5 s here: a loaded host, a slow
		// mgmt) makes the host's lease stale, and its consumer loops stop
		// until the next good one. The run they were in is cancelled; hostd
		// hands the batch back uncounted, so the message comes again as
		// attempt 1. (#387: it was retried as attempt 2, and a wait for
		// attempt 1 never ended.)
		//
		// The stall starts once queue() is in the slow run (GET
		// /slow-started), not after a fixed sleep: a loaded runner could
		// claim the message late, and a stall that began before the claim
		// cancelled a pull rather than the run, or none at all (#1137). The
		// poll's deadline is only a failure bound; the run's 12 s leave the
		// stall 7 s past its 5 s FenceAfter.
		call("/send", "k", "sh1", "do", "slow-once") // its first run takes 12 s
		var started int64                            // when the slow run started, by workerd's clock (ms)
		deadline := time.Now().Add(deliveryWait)
		for {
			if at, ok := call("/slow-started", "k", "sh1")["at"].(float64); ok {
				started = int64(at)
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("queue() did not start sh1's slow run within %v; log: %+v", deliveryWait, recs())
			}
			time.Sleep(50 * time.Millisecond)
		}
		e.Hooks.DelayHeartbeat(7 * time.Second) // stale 5 s in, fresh again at 7 s
		got := wait("sh1", 1)
		time.Sleep(time.Second)
		redelivered := false
		for _, r := range recs() {
			if r.K == "sh1" && r.Attempts != 1 {
				t.Fatalf("a delivery hostd cancelled counted as an attempt: %+v", r)
			}
			redelivered = redelivered || (r.K == "sh1" && r.At > started)
		}
		if !redelivered {
			t.Fatalf("sh1 was not cancelled and redelivered: the slow run started at %d and finished as %+v", started, got)
		}
	})

	t.Run("ConsumerCrash", func(t *testing.T) {
		call("/send", "k", "h1", "do", "hang-once")
		wait("h1", 1)
		pid := workloadStatus(t, e, "queues").PID
		if pid == 0 {
			t.Fatal("no workerd pid")
		}
		// The whole process group: workerd (and a sandbox launcher, if any).
		if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		// workerd restarts; the batch's leases expire (3 s) and it comes back.
		wait("h1", 2)
	})

	t.Run("FencedHostConsumesNothing", func(t *testing.T) {
		e.Hooks.SetHeartbeatsDown(true)
		deadline := time.Now().Add(20 * time.Second) // FenceAfter 5 s, with room for a loaded runner
		for workloadStatus(t, e, "queues").PID != 0 {
			if time.Now().After(deadline) {
				t.Fatal("workload not fenced")
			}
			time.Sleep(50 * time.Millisecond)
		}
		// Self-fencing cancelled the host's long polls (stopConsumers), but
		// mgmt sees a pull end only once the closed connection reaches its
		// handler. A message sent before then is claimed for a caller that
		// is gone: hostd never reads it, and it comes back when mgmt hands
		// it back or its lease expires (mgmt/queueclaimgone.go). That is
		// not the host consuming, so wait it out: from here on, a claim can
		// only come from a pull the fenced host started (#140).
		deadline = time.Now().Add(20 * time.Second) // a failure bound only
		for e.Hooks.QueuePullsInFlight(e.TenantID, "jobs") != 0 {
			if time.Now().After(deadline) {
				t.Fatal("the fenced host's pulls are still in flight at mgmt")
			}
			time.Sleep(10 * time.Millisecond)
		}
		// An operator sends while the host is cut off: it waits in mgmt,
		// unclaimed. (A fenced host's long poll used to claim it and hand it
		// back, #140: with a workerd still up it could have consumed it.)
		claims := e.Hooks.QueueClaims(e.TenantID, "jobs")
		if err := e.Mgmt.Do(context.Background(), "POST", "/v1/tenants/"+e.TenantID+"/queues/jobs/messages",
			map[string]any{"messages": []any{map[string]any{"body": []byte(`{"k":"op1"}`), "contentType": "json"}}}, nil); err != nil {
			t.Fatal(err)
		}
		time.Sleep(1500 * time.Millisecond)
		if n := e.Hooks.QueueBacklog(e.TenantID, "jobs"); n < 1 {
			t.Fatalf("backlog while fenced: %d", n)
		}
		if n := e.Hooks.QueueClaims(e.TenantID, "jobs") - claims; n != 0 {
			t.Fatalf("the fenced host claimed %d message(s)", n)
		}
		if n := e.Hooks.QueuePullsInFlight(e.TenantID, "jobs"); n != 0 {
			t.Fatalf("the fenced host has %d pull(s) in flight", n)
		}
		e.Hooks.SetHeartbeatsDown(false)
		wl = e.WaitActive("queues", dep, 60*time.Second)
		s.waitPeer(wl.IP)
		wait("op1", 1)
	})
}
