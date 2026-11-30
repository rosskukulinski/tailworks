//go:build e2edocluster

package docluster

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// op is one write a writer made.
type op struct {
	key        string
	via        string // instance the request went to
	served     string // instance that answered (x-instance), "" on error
	start, end time.Time
	ok         bool
}

// writer writes keys <prefix>-<n> to object name through in until stop.
func writer(in *instance, name, prefix string, stop <-chan struct{}, mu *sync.Mutex, ops *[]op, wg *sync.WaitGroup) {
	defer wg.Done()
	for n := 0; ; n++ {
		select {
		case <-stop:
			return
		default:
		}
		k := fmt.Sprintf("%s-%05d", prefix, n)
		start := time.Now()
		r, err := in.call(name, "put", "k", k, "v", "1")
		o := op{key: k, via: in.name, start: start, end: time.Now(), ok: err == nil && r.Status == 200}
		if o.ok {
			o.served = r.Instance
		}
		mu.Lock()
		*ops = append(*ops, o)
		mu.Unlock()
		if !o.ok {
			time.Sleep(50 * time.Millisecond)
		}
	}
}

// TestPartitionNotKill is item 4: the owner is cut off from the bucket
// while it keeps running (its proxy holds every request; nothing is
// killed). Checked:
//
//   - no acked write is lost, and no write is acked by two owners at
//     once: every write a acked finished before the first write b acked;
//   - the cut-off owner's late frames (its held uploads, delivered after
//     b took over) are never read: no write that only a could have run
//     after the cut shows up, on b or on a fresh instance after b;
//   - what the cut-off owner does meanwhile (it fences and exits).
//
// The ADR-028 half (mgmt's lease and hostd's self-fence agreeing with the
// node lease) needs hostd and mgmt and is not covered here.
func TestPartitionNotKill(t *testing.T) {
	rf := startRustFS(t)
	bk := rf.bucket(t, "partition")
	c := newCluster(t, rf, "partition", divisor())
	a := c.start("a", "")
	b := c.start("b", "")
	a.mustCall(t, "p", "put", "k", "seed", "v", "1")
	if r := b.mustCall(t, "p", "whoami"); r.Body["instance"] != "a" {
		t.Fatalf("p owned by %v, want a", r.Body["instance"])
	}

	var mu sync.Mutex
	var ops []op
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(2)
	go writer(a, "p", "a", stop, &mu, &ops, &wg)
	go writer(b, "p", "b", stop, &mu, &ops, &wg)
	time.Sleep(time.Second)

	// Cut a off with a commit in flight: first hold only its log uploads
	// until one is held (leases still pass, so a stays owner), then hold
	// everything. That upload reaches the bucket late, after b's takeover.
	holdStart := time.Now()
	a.proxy.setRule(logWrites(hold))
	for w := time.Now(); a.proxy.held.Load() == 0; {
		if time.Since(w) > 10*time.Second {
			t.Fatal("no log upload from a to hold")
		}
		time.Sleep(time.Millisecond)
	}
	a.proxy.setRule(all(hold))
	cut := time.Now()

	// Run until b has acked writes for a while (or give up).
	deadline := cut.Add(90 * time.Second)
	var firstB time.Time
	for time.Now().Before(deadline) {
		mu.Lock()
		for _, o := range ops {
			if o.ok && o.served == "b" && (firstB.IsZero() || o.end.Before(firstB)) {
				firstB = o.end
			}
		}
		mu.Unlock()
		if !firstB.IsZero() && time.Since(firstB) > 2*time.Second {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if firstB.IsZero() {
		close(stop)
		wg.Wait()
		t.Fatalf("b never took the object over after a was cut off\n--- a ---\n%s\n--- b ---\n%s", tail(a.log.String(), 20), tail(b.log.String(), 20))
	}
	t.Logf("b acked its first write %s after the cut", firstB.Sub(cut).Round(time.Millisecond))
	if a.exited() {
		t.Logf("a (cut off, not killed) exited %s after the cut: %v; last log lines:\n%s", a.exitAt.Sub(cut).Round(time.Millisecond), a.exitErr, tail(a.log.String(), 4))
	} else {
		t.Logf("a (cut off, not killed) is still running %s after the cut", time.Since(cut).Round(time.Millisecond))
	}

	// Deliver a's held requests now: its late frames reach the bucket
	// after b's epoch began.
	heldN := a.proxy.held.Load()
	mark := a.proxy.mark()
	a.proxy.setRule(nil)
	time.Sleep(2 * time.Second)
	close(stop)
	wg.Wait()
	late, lateSnap, lateLease := 0, 0, 0
	for _, r := range a.proxy.requests(mark) {
		if r.Fault != hold || r.Method != "PUT" || r.Status != 200 {
			continue
		}
		switch {
		case strings.Contains(r.Key, "/log/"):
			late++
		case strings.Contains(r.Key, "/snapshot/"):
			lateSnap++
		case strings.Contains(r.Key, "/nodes/"):
			lateLease++
		}
	}
	t.Logf("a's held requests: %d; stored late by the bucket: %d log uploads, %d snapshots, %d lease renewals", heldN, late, lateSnap, lateLease)
	if late == 0 {
		t.Fatal("no late log frame from a reached the bucket, so the late-frame check would be vacuous")
	}

	// Classify.
	var lastA time.Time
	acked := map[string]bool{}
	// Unacked writes via a that ended after the hold began: their uploads,
	// if any, were held, so their frames reach the bucket only late.
	onlyA := map[string]bool{}
	for _, o := range ops {
		if o.ok {
			acked[o.key] = true
			if o.served == "a" && o.end.After(lastA) {
				lastA = o.end
			}
			continue
		}
		if o.via == "a" && o.end.After(holdStart) {
			onlyA[o.key] = true
		}
	}
	nA, nB := 0, 0
	for _, o := range ops {
		if o.ok && o.served == "a" {
			nA++
		}
		if o.ok && o.served == "b" {
			nB++
		}
	}
	t.Logf("%d writes: %d acked by a, %d acked by b, %d unacked; a's last ack %s after the cut", len(ops), nA, nB, len(ops)-nA-nB, lastA.Sub(cut).Round(time.Millisecond))
	if !lastA.Before(firstB) {
		t.Errorf("two owners acked writes at once: a's last ack at %s, b's first at %s (after the cut)", lastA.Sub(cut), firstB.Sub(cut))
	}

	check := func(in *instance) {
		t.Helper()
		r, _ := in.eventually(t, 60*time.Second, "p", "dump")
		kv, _ := r.Body["kv"].(map[string]any)
		for k := range acked {
			if kv[k] == nil {
				t.Errorf("%s: acked write %s is missing", in.name, k)
			}
		}
		for k := range onlyA {
			if kv[k] != nil {
				t.Errorf("%s: %s, which only the cut-off owner could have run, is present: its late frames were read", in.name, k)
			}
		}
		t.Logf("%s: %d keys; all %d acked writes present; none of the %d unacked writes via a whose frames could only arrive late", in.name, len(kv), len(acked), len(onlyA))
	}
	check(b)

	// A fresh owner after b restores from the bucket, late frames and all.
	a.kill()
	b.kill()
	d := c.start("d", "")
	check(d)

	keys, _, err := bk.list(c.prefix+"/v1/do/", 0)
	if err == nil {
		t.Logf("bucket objects under v1/do/ at the end: %d", len(keys))
	}
}

// TestPartitionFenceAgreesWithADR028 is the other half of item 4: mgmt's
// placement lease and hostd's self-fence (ADR-028) agreeing with cluster
// mode's node lease about who owns an object.
func TestPartitionFenceAgreesWithADR028(t *testing.T) {
	t.Skip("#680 item 4, ADR-028 half: needs cluster mode wired into hostd and mgmt; this suite runs workerd directly. TestPartitionNotKill covers the bucket half (one acking owner, late frames unread)")
}
