//go:build e2edocluster

package docluster

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestCommitLatency is item 7: what a gated DO write costs in cluster
// mode against a stock local-disk workerd running the same Worker, for
// sequential writes (one commit group each) and for concurrent writers
// to one object (commits grouped into fewer uploads). Each group commit
// is one log PUT plus one leader.json GET; the proxy's per-request figures
// are the bucket's side of it. The figures go to the log and to
// results/TestCommitLatency/latency.txt.
//
// Against the local RustFS container these are loopback numbers. The
// figure the design note needs is against a bucket on another machine on
// the tailnet: point TW_DOC_S3_ENDPOINT (and _KEY, _SECRET) at one and
// run this test alone.
func TestCommitLatency(t *testing.T) {
	rf := startRustFS(t)
	// The bucket's own name: against TW_DOC_S3_ENDPOINT it has a suffix.
	bk := rf.bucket(t, "latency").bucket
	const n = 200
	var out strings.Builder
	fmt.Fprintf(&out, "bucket: %s (%s)\n", rf.where(), time.Now().Format(time.RFC3339))

	measure := func(in *instance, obj string, pad int) []time.Duration {
		t.Helper()
		for i := 0; i < 5; i++ { // warm: claim, restore, open
			in.mustCall(t, obj, "put", "k", "warm", "v", "1")
		}
		d := make([]time.Duration, 0, n)
		for i := 0; i < n; i++ {
			r := in.mustCall(t, obj, "put", "k", fmt.Sprintf("k%04d", i), "v", "1", "pad", fmt.Sprint(pad))
			d = append(d, r.Elapsed)
		}
		return d
	}

	plain := newCluster(t, rf, bk, 0)
	p := plain.start("plain", "")
	c := newCluster(t, rf, bk, divisor())
	a := c.start("a", "")

	for _, pad := range []int{0, 16 << 10} {
		base := measure(p, fmt.Sprintf("seq-%d", pad), pad)
		mark := a.proxy.mark()
		cl := measure(a, fmt.Sprintf("seq-%d", pad), pad)
		puts, gets := bucketTimes(a.proxy.requests(mark))
		line := fmt.Sprintf("sequential writes, %d B padding, n=%d: local-disk %s | cluster %s | added p50 %s | %d log PUTs %s | %d leader.json GETs %s | p50 not in PUT+GET %s",
			pad, n, pct(base), pct(cl), (q(cl, 50) - q(base, 50)).Round(10*time.Microsecond), len(puts), pct(puts), len(gets), pct(gets),
			(q(cl, 50) - q(puts, 50) - q(gets, 50) - q(base, 50)).Round(10*time.Microsecond))
		t.Log(line)
		out.WriteString(line + "\n")
	}

	// Concurrent writers to one object: group commit.
	for _, w := range []int{4, 16} {
		obj := fmt.Sprintf("conc-%d", w)
		a.mustCall(t, obj, "put", "k", "warm", "v", "1")
		mark := a.proxy.mark()
		var mu sync.Mutex
		var d []time.Duration
		var wg sync.WaitGroup
		start := time.Now()
		for g := 0; g < w; g++ {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for i := 0; i < n/w; i++ {
					r := a.mustCall(t, obj, "put", "k", fmt.Sprintf("g%02d-%04d", g, i), "v", "1")
					mu.Lock()
					d = append(d, r.Elapsed)
					mu.Unlock()
				}
			}(g)
		}
		wg.Wait()
		el := time.Since(start)
		puts, _ := bucketTimes(a.proxy.requests(mark))
		line := fmt.Sprintf("%d concurrent writers to one object, %d writes in %s (%.0f/s): latency %s | %d log PUTs (%.1f writes per upload)",
			w, len(d), el.Round(time.Millisecond), float64(len(d))/el.Seconds(), pct(d), len(puts), float64(len(d))/float64(max(1, len(puts))))
		t.Log(line)
		out.WriteString(line + "\n")
	}
	os.WriteFile(filepath.Join(artifactDir(t), "latency.txt"), []byte(out.String()), 0o644)
}

// bucketTimes splits a proxy log into log-upload PUT and leader.json GET
// durations.
func bucketTimes(rs []reqRecord) (puts, gets []time.Duration) {
	for _, r := range rs {
		switch {
		case r.Method == "PUT" && strings.Contains(r.Key, "/log/"):
			puts = append(puts, r.Elapsed)
		case r.Method == "GET" && isLeaderRecord(r.Key):
			gets = append(gets, r.Elapsed)
		}
	}
	return
}

func q(d []time.Duration, p int) time.Duration {
	if len(d) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	i := (len(s)*p + 99) / 100
	if i > 0 {
		i--
	}
	return s[i]
}

func pct(d []time.Duration) string {
	r := func(x time.Duration) time.Duration { return x.Round(10 * time.Microsecond) }
	return fmt.Sprintf("p50 %s p95 %s p99 %s", r(q(d, 50)), r(q(d, 95)), r(q(d, 99)))
}
