// Package upstreamtest is a fake app behind the platform's proxies, for
// their tests. It answers with a head of an exact size, so a test can put
// an answer at netd.UpstreamHeaderMax and one byte over it (#1115).
package upstreamtest

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/netd"
)

// Body is the body of every answer.
const Body = "ok"

// Path asks Serve for an answer whose head (the status line, the header
// lines and the blank line) is n bytes long.
func Path(n int) string { return "/head/" + strconv.Itoa(n) }

// answerHead is the head of a 200 answer of Body, n bytes long: an X-Pad
// header of pad bytes fills it.
func answerHead(n int) (head string, pad int) {
	const end = "\r\n\r\n"
	pre := "HTTP/1.1 200 OK\r\nContent-Length: " + strconv.Itoa(len(Body)) + "\r\nX-Pad: "
	pad = n - len(pre) - len(end)
	return pre + strings.Repeat("x", pad) + end, pad
}

// Serve answers the requests on ln's connections as an app does, keeping
// each connection open for the next request: GET Path(n) gets a 200
// whose head is n bytes long, then Body. When the proxy closes a
// connection, the path of the last request answered on it is sent on the
// channel returned. Serve returns at once; it stops when ln is closed.
func Serve(ln net.Listener) <-chan string {
	closed := make(chan string, 64)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveConn(c, closed)
		}
	}()
	return closed
}

func serveConn(c net.Conn, closed chan<- string) {
	defer c.Close()
	br, last := bufio.NewReader(c), ""
	for {
		req, err := http.ReadRequest(br)
		if err != nil {
			select {
			case closed <- last:
			default:
			}
			return
		}
		io.Copy(io.Discard, req.Body)
		n, _ := strconv.Atoi(strings.TrimPrefix(req.URL.Path, "/head/"))
		head, _ := answerHead(n)
		last = req.URL.Path
		// A proxy that refuses the answer hangs up while it is written:
		// the write fails, and the next read sees the close.
		io.WriteString(c, head+Body)
	}
}

// CheckCap sends requests through proxy, a handler in front of Serve's
// answers, to the edge of netd.UpstreamHeaderMax. An answer whose head is
// exactly the cap reaches the caller whole. One byte more is the
// documented upstream_unavailable answer, whose detail names the cap, and
// the proxy closes the connection that carried it rather than keep or
// pool it. The proxy then passes the next answer at the cap. closed is
// Serve's channel.
func CheckCap(t testing.TB, closed <-chan string, proxy http.Handler) {
	t.Helper()
	CheckCapCode(t, closed, proxy, netd.CodeUpstreamUnavailable)
}

// CheckCapCode is CheckCap for a proxy that answers an answer over the cap
// with code rather than upstream_unavailable: the egress proxy, which
// answers a Worker's fetch() with dial_failed (#1122).
func CheckCapCode(t testing.TB, closed <-chan string, proxy http.Handler, code string) {
	t.Helper()
	front := httptest.NewServer(proxy)
	t.Cleanup(front.Close)
	client := front.Client()
	client.Timeout = time.Minute // a hang fails the test, slowly
	get := func(path string) (*http.Response, []byte) {
		t.Helper()
		resp, err := client.Get(front.URL + path)
		if err != nil {
			t.Fatalf("GET %s through the proxy: %v", path, err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("GET %s through the proxy: reading the answer: %v", path, err)
		}
		return resp, b
	}
	at, over := netd.UpstreamHeaderMax, netd.UpstreamHeaderMax+1

	pass := func(what string) {
		t.Helper()
		resp, b := get(Path(at))
		_, pad := answerHead(at)
		if got := len(resp.Header.Get("X-Pad")); resp.StatusCode != 200 || string(b) != Body || got != pad {
			t.Fatalf("%s, a head of %d bytes: %d, %q, an X-Pad of %d bytes; want 200, %q and %d bytes",
				what, at, resp.StatusCode, clip(b), got, Body, pad)
		}
	}
	pass("at the cap")

	resp, b := get(Path(over))
	var e struct{ Code, Detail string }
	json.Unmarshal(b, &e)
	want := (&netd.Error{Code: code}).Status()
	if resp.StatusCode != want || resp.Header.Get(netd.HeaderError) != code || e.Code != code {
		t.Fatalf("over the cap, a head of %d bytes: %d, %s %q, %q; want %d %s", over,
			resp.StatusCode, netd.HeaderError, resp.Header.Get(netd.HeaderError), clip(b), want, code)
	}
	if !strings.Contains(e.Detail, strconv.Itoa(netd.UpstreamHeaderMax)) {
		t.Errorf("over the cap: the detail %q doesn't name the cap (%d bytes)", e.Detail, netd.UpstreamHeaderMax)
	}
	t.Logf("over the cap: %d %s", resp.StatusCode, b)

	// Generous: the proxy closes the connection as it fails the request,
	// so the deadline only allows for a loaded machine.
	deadline := time.After(30 * time.Second)
	for p := ""; p != Path(over); {
		select {
		case p = <-closed:
		case <-deadline:
			t.Fatalf("the proxy still had the connection that answered a head of %d bytes open after 30 s", over)
		}
	}
	pass("at the cap, after an answer over it")
}

// clip keeps a failure message short if an answer carries the padding.
func clip(b []byte) string {
	if len(b) > 512 {
		return string(b[:512]) + "…"
	}
	return string(b)
}
