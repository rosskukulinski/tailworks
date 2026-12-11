package netd_test

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/netd"
)

// rawUpstream serves each conn on a unix socket with handle, after reading
// the request headers. A Close of the conn shuts the socket down before it
// closes the descriptor (rawUpstreamConn).
func rawUpstream(t *testing.T, handle func(c net.Conn, req *http.Request)) string {
	t.Helper()
	sock := filepath.Join(newRundir(t), "up.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c = rawUpstreamConn{c.(*net.UnixConn)}
			go func() {
				defer c.Close()
				br := bufio.NewReader(c)
				for {
					req, err := http.ReadRequest(br)
					if err != nil {
						return
					}
					handle(c, req)
					if req.Close {
						return
					}
				}
			}()
		}
	}()
	return sock
}

// rawUpstreamConn is an accepted upstream conn whose Close shuts the
// socket down (both directions) before closing the descriptor, so the proxy
// sees the close at once (#429).
//
// A plain Close only drops this process's descriptor. On macOS, Go's accept
// sets close-on-exec in a second syscall without holding syscall.ForkLock
// (internal/poll/sys_cloexec.go), so a child forked in between, such as the
// workerd a parallel test starts, inherits the accepted socket. The socket
// then stays open until that child exits: the proxy got no EOF or EPIPE and
// answered when the other test's workerd stopped, 12 s later
// (TestWorkerdKeepsIdleConnLongerThanUpstream runs 12 s). shutdown acts on
// the socket itself, whoever else holds a descriptor for it.
type rawUpstreamConn struct{ *net.UnixConn }

func (c rawUpstreamConn) Close() error {
	c.CloseRead()
	c.CloseWrite()
	return c.UnixConn.Close()
}

// TestKeepEarlyAnswerWithoutConnectionClose: an upstream that answers
// without reading the body and closes, without announcing the close. The
// caller gets the answer, and the next request doesn't fail on the dead
// conn. (TestUnixUpstreamEarlyAnswer is the one that catches #288 itself;
// this and TestKeepEarlyAnswerNoAnswer guard the edge cases of the fix.)
func TestKeepEarlyAnswerWithoutConnectionClose(t *testing.T) {
	t.Parallel()
	sock := rawUpstream(t, func(c net.Conn, req *http.Request) {
		if req.Method == http.MethodPost {
			io.WriteString(c, "HTTP/1.1 413 Request Entity Too Large\r\nContent-Length: 3\r\n\r\nbig")
			c.Close()
			return
		}
		io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
	})
	front := httptest.NewServer(netd.UnixUpstream(sock))
	t.Cleanup(front.Close)
	body := bytes.Repeat([]byte("x"), 200<<10)
	for i := 0; i < 50; i++ {
		resp, err := http.Post(front.URL, "application/octet-stream", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusRequestEntityTooLarge || string(b) != "big" {
			t.Fatalf("POST %d: %d %s", i, resp.StatusCode, b)
		}
		resp, err = http.Get(front.URL)
		if err != nil {
			t.Fatal(err)
		}
		b, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET after POST %d: %d %s", i, resp.StatusCode, b)
		}
	}
}

// TestKeepEarlyAnswerNoAnswer: an upstream that closes mid-body without
// answering still gives the caller a prompt 503. The 5 s bound is the
// behaviour under test. A slow POST prints its phase timeline
// (upstream_early_trace_test.go, #429).
func TestKeepEarlyAnswerNoAnswer(t *testing.T) {
	t.Parallel()
	tr := newEarlyTracer()
	sock := rawUpstream(t, func(c net.Conn, req *http.Request) {
		tl := tr.of(req.Header)
		tl.mark("upstream", "got headers")
		n, err := io.CopyN(io.Discard, req.Body, 1000)
		tl.mark("upstream", "read %d body bytes (err %v)", n, err)
		c.Close()
		tl.mark("upstream", "closed")
	})
	front := httptest.NewServer(tr.proxy(netd.UnixUpstream(sock)))
	t.Cleanup(front.Close)
	body := bytes.Repeat([]byte("x"), 200<<10)
	for i := 0; i < 20; i++ {
		tl := tr.start(i)
		req, err := tl.newRequest(front.URL, i, body)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST %d: %v; timeline:%s", i, err, tl)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		tl.mark("client", "read response body (%d bytes)", len(b))
		if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(b), "upstream_unavailable") {
			t.Fatalf("POST %d: %d %s; timeline:%s", i, resp.StatusCode, b, tl)
		}
		d := time.Since(tl.start)
		if d > 5*time.Second {
			t.Fatalf("POST %d took %v; timeline:%s", i, d, tl)
		}
		if d > time.Second {
			t.Logf("POST %d took %v (under the 5 s bound); timeline:%s", i, d, tl)
		}
	}
}
