//go:build e2edocluster

package docluster

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Per-request phases at the bucket proxy (issue #695): which connection a
// request came on, when its body ended, and when the bucket's answer
// began. TestCommitPhases lines them up with the client's own timestamps
// to split one gated write's latency into workerd's work before the
// upload, the upload, the gap to the leader.json re-read, the re-read,
// and workerd's work after it.

// phaseConn is the client connection a request came on.
type phaseConn struct {
	ID  int64 // in accept order, per proxy process
	Nth int   // 1 for the connection's first request
}

// phases are offsets from the request's start (the handler's entry).
type phases struct {
	BodyEnd  time.Duration // the request body's EOF, as the proxy forwarded it
	Upstream time.Duration // the bucket's response head arrived
}

type phaseConnKey struct{}
type phaseKey struct{}

type phaseConnState struct {
	id  int64
	nth atomic.Int64
}

var phaseConnSeq atomic.Int64

func phaseConnContext(ctx context.Context, _ net.Conn) context.Context {
	return context.WithValue(ctx, phaseConnKey{}, &phaseConnState{id: phaseConnSeq.Add(1)})
}

type phaseRec struct {
	start time.Time
	mu    sync.Mutex
	conn  phaseConn
	ph    phases
}

func (p *phaseRec) mark(f *time.Duration) {
	p.mu.Lock()
	if *f == 0 {
		*f = time.Since(p.start)
	}
	p.mu.Unlock()
}

// withPhases attaches a phase record to r and times its body's end.
func withPhases(r *http.Request, start time.Time) *http.Request {
	rec := &phaseRec{start: start}
	if cs, ok := r.Context().Value(phaseConnKey{}).(*phaseConnState); ok {
		rec.conn = phaseConn{ID: cs.id, Nth: int(cs.nth.Add(1))}
	}
	r = r.WithContext(context.WithValue(r.Context(), phaseKey{}, rec))
	if r.Body != nil && r.Body != http.NoBody {
		r.Body = &phaseBody{ReadCloser: r.Body, rec: rec}
	}
	return r
}

func phasesOf(r *http.Request) (phaseConn, phases) {
	rec, ok := r.Context().Value(phaseKey{}).(*phaseRec)
	if !ok {
		return phaseConn{}, phases{}
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.conn, rec.ph
}

type phaseBody struct {
	io.ReadCloser
	rec *phaseRec
}

func (b *phaseBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		b.rec.mark(&b.rec.ph.BodyEnd)
	}
	return n, err
}

// phaseTransport notes when the bucket's response head arrives.
type phaseTransport struct{ next http.RoundTripper }

func (t phaseTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(r)
	if rec, ok := r.Context().Value(phaseKey{}).(*phaseRec); ok {
		rec.mark(&rec.ph.Upstream)
	}
	return resp, err
}

// TestCommitPhases splits one sequential gated write's latency into
// phases (issue #695). For each write it lines the client's send and
// receive times up with the proxy's log of the write's log PUT and
// leader.json GET:
//
//	before PUT    client send -> PUT reaches the proxy: the request into
//	              workerd, the Worker, SQLite's commit, the capture,
//	              staging and compressing the batch, writing the node's
//	              copy, and hyper sending the request
//	PUT           at the proxy: body, the bucket, the answer
//	PUT -> GET    the PUT's answer leaves the proxy -> the GET arrives
//	GET           leader.json at the proxy
//	after GET     the GET's answer leaves the proxy -> the client has
//	              its response: the ack, the output gate, the response
//
// and reports each phase's p50 next to the same write on a stock
// local-disk workerd. The figures go to the log and to
// results/TestCommitPhases/phases.txt.
//
// On macOS "before PUT" is about 6 ms longer than on Linux: a replicated
// object's SQLite runs on workerd's KJ VFS, which syncs the WAL at each
// commit with fcntl(F_FULLFSYNC) on the event loop's thread (ADR-056
// §Measured, #695).
func TestCommitPhases(t *testing.T) {
	rf := startRustFS(t)
	bk := rf.bucket(t, "phases").bucket
	const n = 200
	var out strings.Builder
	fmt.Fprintf(&out, "bucket: %s (%s)\n", rf.where(), time.Now().Format(time.RFC3339))

	plain := newCluster(t, rf, bk, 0)
	p := plain.start("plain", "")
	c := newCluster(t, rf, bk, divisor())
	a := c.start("a", "")

	type write struct{ t0, t1 time.Time }
	run := func(in *instance, obj string, pad int) []write {
		for i := 0; i < 5; i++ {
			in.mustCall(t, obj, "put", "k", "warm", "v", "1")
		}
		ws := make([]write, 0, n)
		for i := 0; i < n; i++ {
			t0 := time.Now()
			in.mustCall(t, obj, "put", "k", fmt.Sprintf("k%04d", i), "v", "1", "pad", fmt.Sprint(pad))
			ws = append(ws, write{t0, time.Now()})
		}
		return ws
	}
	end := func(r reqRecord) time.Time { return r.At.Add(r.Elapsed) }

	for _, pad := range []int{0, 16 << 10} {
		var base []time.Duration
		for _, w := range run(p, fmt.Sprintf("seq-%d", pad), pad) {
			base = append(base, w.t1.Sub(w.t0))
		}
		mark := a.proxy.mark()
		ws := run(a, fmt.Sprintf("seq-%d", pad), pad)
		reqs := a.proxy.requests(mark)
		var total, before, put, putBody, putBucket, between, get, after []time.Duration
		var reused, matched, extra int
		for _, w := range ws {
			var pr, gr *reqRecord
			others := 0
			for i := range reqs {
				r := &reqs[i]
				if r.At.Before(w.t0) || end(*r).After(w.t1) {
					continue
				}
				switch {
				case r.Method == "PUT" && strings.Contains(r.Key, "/log/") && pr == nil:
					pr = r
				case r.Method == "GET" && isLeaderRecord(r.Key) && pr != nil && gr == nil:
					gr = r
				default:
					others++
				}
			}
			if pr == nil || gr == nil {
				continue
			}
			matched++
			extra += others
			if pr.Conn.Nth > 1 {
				reused++
			}
			if gr.Conn.Nth > 1 {
				reused++
			}
			total = append(total, w.t1.Sub(w.t0))
			before = append(before, pr.At.Sub(w.t0))
			put = append(put, pr.Elapsed)
			putBody = append(putBody, pr.Phase.BodyEnd)
			putBucket = append(putBucket, pr.Phase.Upstream-pr.Phase.BodyEnd)
			between = append(between, gr.At.Sub(end(*pr)))
			get = append(get, gr.Elapsed)
			after = append(after, w.t1.Sub(end(*gr)))
		}
		r := func(d time.Duration) time.Duration { return d.Round(10 * time.Microsecond) }
		lines := []string{
			fmt.Sprintf("sequential writes, %d B padding: %d of %d matched to one log PUT + one leader.json GET (%d other bucket requests in their windows); %d of %d requests on a reused connection",
				pad, matched, n, extra, reused, 2*matched),
			fmt.Sprintf("  local-disk total     p50 %s", r(q(base, 50))),
			fmt.Sprintf("  cluster total        %s", pct(total)),
			fmt.Sprintf("  before PUT           %s", pct(before)),
			fmt.Sprintf("  PUT                  %s (body in %s, bucket %s)", pct(put), r(q(putBody, 50)), r(q(putBucket, 50))),
			fmt.Sprintf("  PUT -> GET           %s", pct(between)),
			fmt.Sprintf("  GET leader.json      %s", pct(get)),
			fmt.Sprintf("  after GET            %s", pct(after)),
			fmt.Sprintf("  sum of p50s - local-disk p50, outside PUT and GET: %s",
				r(q(before, 50)+q(between, 50)+q(after, 50)-q(base, 50))),
		}
		for _, l := range lines {
			t.Log(l)
			out.WriteString(l + "\n")
		}
	}
	os.WriteFile(filepath.Join(artifactDir(t), "phases.txt"), []byte(out.String()), 0o644)
}

// isLeaderRecord is the per-object record the commit path re-reads after
// each upload: leader.json (own.json in earlier workerd releases).
func isLeaderRecord(key string) bool {
	return strings.HasSuffix(key, "/leader.json") || strings.HasSuffix(key, "/own.json")
}
