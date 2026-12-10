package netd_test

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"time"
)

// Phase timelines for TestKeepEarlyAnswerNoAnswer (#429). That test once
// saw a POST take 12 s where it normally takes milliseconds: a forked
// workerd had inherited the upstream's socket (rawUpstreamConn). Each POST
// records when the client, the proxy handler and the upstream reach each
// phase, and the test prints the timeline when a POST is slow, so a new
// cause shows where the time went. Everything here is test-side wrapping: production code is
// unchanged.

// earlyTraceHeader carries the POST's index from the client through the
// proxy to the upstream, so each side records into that POST's timeline.
const earlyTraceHeader = "X-Early-Trace"

// earlyTracer holds the timelines of one test's POSTs, by index.
type earlyTracer struct {
	mu    sync.Mutex
	lines map[string]*earlyTimeline
}

func newEarlyTracer() *earlyTracer {
	return &earlyTracer{lines: map[string]*earlyTimeline{}}
}

// start begins the timeline of POST i.
func (tr *earlyTracer) start(i int) *earlyTimeline {
	tl := &earlyTimeline{start: time.Now()}
	tr.mu.Lock()
	tr.lines[fmt.Sprint(i)] = tl
	tr.mu.Unlock()
	return tl
}

// of returns the timeline of the request with h's trace header, or a
// throwaway one when it has none.
func (tr *earlyTracer) of(h http.Header) *earlyTimeline {
	tr.mu.Lock()
	tl := tr.lines[h.Get(earlyTraceHeader)]
	tr.mu.Unlock()
	if tl == nil {
		tl = &earlyTimeline{start: time.Now()}
		tl.mark("trace", "request without a known "+earlyTraceHeader+" header")
	}
	return tl
}

type earlyEvent struct {
	at   time.Duration
	side string
	what string
}

// earlyTimeline is one POST's phase times, relative to its start.
type earlyTimeline struct {
	start time.Time

	mu sync.Mutex
	ev []earlyEvent
}

func (tl *earlyTimeline) mark(side, format string, args ...any) {
	at := time.Since(tl.start)
	tl.mu.Lock()
	tl.ev = append(tl.ev, earlyEvent{at, side, fmt.Sprintf(format, args...)})
	tl.mu.Unlock()
}

func (tl *earlyTimeline) String() string {
	tl.mu.Lock()
	defer tl.mu.Unlock()
	var b strings.Builder
	for _, e := range tl.ev {
		fmt.Fprintf(&b, "\n  %+11.6fs  %-8s %s", e.at.Seconds(), e.side, e.what)
	}
	return b.String()
}

// clientTrace records the client's connection and request phases.
func (tl *earlyTimeline) clientTrace() *httptrace.ClientTrace {
	const s = "client"
	return &httptrace.ClientTrace{
		GetConn: func(string) { tl.mark(s, "get conn") },
		GotConn: func(i httptrace.GotConnInfo) {
			tl.mark(s, "got conn (reused %v, was idle %v for %v)", i.Reused, i.WasIdle, i.IdleTime)
		},
		ConnectStart: func(string, string) { tl.mark(s, "connect start") },
		ConnectDone: func(_, _ string, err error) {
			tl.mark(s, "connect done (err %v)", err)
		},
		WroteHeaders: func() { tl.mark(s, "wrote headers") },
		WroteRequest: func(i httptrace.WroteRequestInfo) {
			tl.mark(s, "wrote request (err %v)", i.Err)
		},
		GotFirstResponseByte: func() { tl.mark(s, "got first response byte") },
	}
}

// earlyTracedBody records how a request body is read: the first read,
// each 64 KiB, any read that comes 100 ms or more after the previous one,
// the end and the close.
type earlyTracedBody struct {
	r    io.Reader
	c    io.Closer // nil for the client's body
	tl   *earlyTimeline
	side string

	mu   sync.Mutex
	n    int64
	last time.Time
	done bool
}

const earlyTraceStep = 64 << 10

func (b *earlyTracedBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case b.last.IsZero():
		b.tl.mark(b.side, "body: first read")
	case now.Sub(b.last) >= 100*time.Millisecond:
		b.tl.mark(b.side, "body: read after a %v gap, at byte %d", now.Sub(b.last).Round(time.Millisecond), b.n)
	}
	b.last = now
	before := b.n
	b.n += int64(n)
	if b.n/earlyTraceStep > before/earlyTraceStep {
		b.tl.mark(b.side, "body: %d bytes read", b.n)
	}
	if err != nil && !b.done {
		b.done = true
		b.tl.mark(b.side, "body: read ended after %d bytes (%v)", b.n, err)
	}
	return n, err
}

func (b *earlyTracedBody) Close() error {
	b.mu.Lock()
	n := b.n
	b.mu.Unlock()
	b.tl.mark(b.side, "body: closed after %d bytes", n)
	if b.c != nil {
		return b.c.Close()
	}
	return nil
}

// newRequest builds POST i to url with body, traced on the client side.
// It sets ContentLength and GetBody as http.NewRequest does for a
// *bytes.Reader, so the request goes out as it would untraced.
func (tl *earlyTimeline) newRequest(url string, i int, body []byte) (*http.Request, error) {
	getBody := func() (io.ReadCloser, error) {
		return &earlyTracedBody{r: bytes.NewReader(body), tl: tl, side: "client"}, nil
	}
	rc, _ := getBody()
	req, err := http.NewRequest(http.MethodPost, url, rc)
	if err != nil {
		return nil, err
	}
	req.ContentLength = int64(len(body))
	req.GetBody = getBody
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set(earlyTraceHeader, fmt.Sprint(i))
	return req.WithContext(httptrace.WithClientTrace(req.Context(), tl.clientTrace())), nil
}

// proxy wraps the proxy handler h to record when it is entered and left,
// how it reads the inbound body and when it answers.
func (tr *earlyTracer) proxy(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tl := tr.of(r.Header)
		tl.mark("proxy", "handler in")
		defer tl.mark("proxy", "handler out")
		r.Body = &earlyTracedBody{r: r.Body, c: r.Body, tl: tl, side: "proxy"}
		h.ServeHTTP(&earlyTracedWriter{ResponseWriter: w, tl: tl}, r)
	})
}

type earlyTracedWriter struct {
	http.ResponseWriter
	tl    *earlyTimeline
	wrote bool
}

func (w *earlyTracedWriter) WriteHeader(code int) {
	w.tl.mark("proxy", "write header %d", code)
	w.ResponseWriter.WriteHeader(code)
}

func (w *earlyTracedWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		w.wrote = true
		w.tl.mark("proxy", "first body write (%d bytes)", len(p))
	}
	return w.ResponseWriter.Write(p)
}

func (w *earlyTracedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
