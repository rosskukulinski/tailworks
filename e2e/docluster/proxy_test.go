//go:build e2edocluster

package docluster

import (
	"bytes"
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fault is what the bucket proxy does with one request.
type fault int

const (
	pass  fault = iota
	fail        // answer 503 SlowDown without forwarding
	stall       // hold the request, forward nothing, until the rule changes
	// hold keeps the request (body and all) until the rule changes, then
	// forwards it even if the client has gone: a partitioned instance's
	// late frames reaching the bucket after its successor took over.
	hold
)

// rule picks a fault for a request (nil: pass everything).
type rule func(r *http.Request) fault

// bucketProxy is an HTTP reverse proxy between one workerd instance and
// RustFS. It records every request and can fail or stall the ones a rule
// picks, so a test can cut one instance off the bucket while it runs (a
// partition, not a kill) or fail only its log uploads (a failed commit).
// The Host header is kept, so the client's SigV4 signature still holds.
type bucketProxy struct {
	srv     *http.Server
	ln      net.Listener
	mu      sync.Mutex
	rule    rule
	changed chan struct{} // closed and replaced on every setRule
	log     []reqRecord
	faulted atomic.Int64
	held    atomic.Int64
}

type reqRecord struct {
	At      time.Time
	Method  string
	Key     string // object key relative to the bucket
	Status  int
	Elapsed time.Duration
	Fault   fault
	Cond    string // If-Match / If-None-Match sent

	// Phases of a forwarded request (latency_phases_test.go): the
	// client's connection and when the request's body ended and the
	// bucket's answer began, as offsets from At.
	Conn  phaseConn
	Phase phases
}

func newBucketProxy(t *testing.T, target string) *bucketProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("http://" + target)
	p := &bucketProxy{ln: ln, changed: make(chan struct{})}
	rp := &httputil.ReverseProxy{
		Transport: phaseTransport{http.DefaultTransport},
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = u.Scheme
			pr.Out.URL.Host = u.Host
			// Host stays the proxy's address: the signature covers it.
			pr.Out.Host = pr.In.Host
		},
		FlushInterval: -1,
		// A cut-off or killed client's cancelled requests are expected.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	p.srv = &http.Server{ConnContext: phaseConnContext, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		r = withPhases(r, start)
		f := p.decide(r)
		for f == stall {
			p.mu.Lock()
			ch := p.changed
			p.mu.Unlock()
			select {
			case <-ch:
				f = p.decide(r)
			case <-r.Context().Done():
				p.record(r, start, 0, stall)
				return
			}
		}
		if f == fail {
			p.faulted.Add(1)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(503)
			w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>SlowDown</Code><Message>injected by the e2e-do-cluster proxy</Message></Error>`))
			p.record(r, start, 503, fail)
			return
		}
		sw := &statusWriter{ResponseWriter: w, status: 200}
		rp.ServeHTTP(sw, r)
		p.record(r, start, sw.status, pass)
	})}
	p.srv.Handler = p.withHold(p.srv.Handler, u)
	go p.srv.Serve(ln)
	t.Cleanup(func() { p.setRule(nil); p.srv.Close() })
	return p
}

// withHold serves requests the rule holds; the rest go to next.
func (p *bucketProxy) withHold(next http.Handler, target *url.URL) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.decide(r) != hold {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		body, _ := io.ReadAll(r.Body)
		p.held.Add(1)
		for p.decide(r) == hold {
			p.mu.Lock()
			ch := p.changed
			p.mu.Unlock()
			<-ch
		}
		out, _ := http.NewRequestWithContext(context.Background(), r.Method, target.Scheme+"://"+target.Host+r.URL.RequestURI(), bytes.NewReader(body))
		out.Header = r.Header.Clone()
		out.Host = r.Host
		out.ContentLength = int64(len(body))
		resp, err := http.DefaultTransport.RoundTrip(out)
		status := 0
		if err == nil {
			status = resp.StatusCode
			for k, v := range resp.Header {
				w.Header()[k] = v
			}
			w.WriteHeader(resp.StatusCode)
			io.Copy(w, resp.Body)
			resp.Body.Close()
		}
		p.record(r, start, status, hold)
	})
}

func (p *bucketProxy) addr() string { return p.ln.Addr().String() }

func (p *bucketProxy) decide(r *http.Request) fault {
	p.mu.Lock()
	ru := p.rule
	p.mu.Unlock()
	if ru == nil {
		return pass
	}
	return ru(r)
}

func (p *bucketProxy) setRule(r rule) {
	p.mu.Lock()
	p.rule = r
	close(p.changed)
	p.changed = make(chan struct{})
	p.mu.Unlock()
}

func (p *bucketProxy) record(r *http.Request, start time.Time, status int, f fault) {
	cond := ""
	if v := r.Header.Get("If-Match"); v != "" {
		cond = "If-Match"
	}
	if v := r.Header.Get("If-None-Match"); v != "" {
		cond = "If-None-Match:" + v
	}
	conn, ph := phasesOf(r)
	p.mu.Lock()
	p.log = append(p.log, reqRecord{At: start, Method: r.Method, Key: objectKey(r.URL.Path), Status: status, Elapsed: time.Since(start), Fault: f, Cond: cond, Conn: conn, Phase: ph})
	p.mu.Unlock()
}

// requests is a copy of the log since index from.
func (p *bucketProxy) requests(from int) []reqRecord {
	p.mu.Lock()
	defer p.mu.Unlock()
	if from > len(p.log) {
		from = len(p.log)
	}
	return append([]reqRecord(nil), p.log[from:]...)
}

func (p *bucketProxy) mark() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.log)
}

// objectKey strips the leading /<bucket>/ of a path-style URL.
func objectKey(path string) string {
	path = strings.TrimPrefix(path, "/")
	if _, k, ok := strings.Cut(path, "/"); ok {
		return k
	}
	return ""
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(c int) {
	s.status = c
	s.ResponseWriter.WriteHeader(c)
}

func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Rules.

func all(f fault) rule { return func(*http.Request) fault { return f } }

// logWrites picks the PUTs of an object's commit log (do/<ns>/<actor>/log/…).
func logWrites(f fault) rule {
	return func(r *http.Request) fault {
		if r.Method == "PUT" && strings.Contains(objectKey(r.URL.Path), "/log/") {
			return f
		}
		return pass
	}
}
