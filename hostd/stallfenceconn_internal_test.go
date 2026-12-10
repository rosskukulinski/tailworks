package hostd

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/netd"
)

// TestStallFenceOpenConnections (#572, nightly routing run 48604324216):
// hostd alone was stopped past the lease (workerd kept running) and the
// workload taken over elsewhere. On resume, the WebSocket frames its
// clients had sent meanwhile were relayed to the old copy, which answered
// them at the old epoch, before the first heartbeat brought the revoke. The
// stall fence gated new requests only. Now a stateful workload's upgraded
// connection is closed at its first read or write after a stall: the queued
// frame reaches no copy, and nothing more is answered on it. A stateless
// workload's connection is untouched.
//
// The fence window is short (2 s) and the test waits it out for real: a
// pass holds until the last heartbeat is FenceAfter old, so moving lastHB
// back wouldn't shut the gate of a connection that already passed. No
// heartbeat runs (the host isn't started), so the gate can't reopen. The
// "before the stall" steps must finish within the 2 s window.
func TestStallFenceOpenConnections(t *testing.T) {
	t.Parallel()
	const fence = 2 * time.Second
	h, _ := ctrHost(t, func(c *Config) { c.FenceAfter = fence })
	be := newStallEchoBackend(t)
	for _, name := range []string{"dp", "web"} {
		w := stallWorkload(h, name, name == "dp")
		w.active.ingress = netd.UnixUpstream(be.sock)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(netd.HeaderObject, r.URL.Query().Get("node"))
		r.Header.Set(netd.HeaderCF, `{"tailscale":{"requester":{"kind":"public"}}}`)
		h.ingressHandler(&tenant{id: "tn"}).ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	h.mu.Lock()
	h.lastHB = time.Now()
	h.mu.Unlock()
	echo := upgradeStallConn(t, srv, "n_dp", "echo")      // client frame → copy
	push := upgradeStallConn(t, srv, "n_dp", "push")      // copy → client
	stateless := upgradeStallConn(t, srv, "n_web", "web") // keeps serving
	for _, c := range []*stallClient{echo, push, stateless} {
		c.send(t, "before")
		if got, err := c.recv(); err != nil || got != "before" {
			t.Fatalf("before the stall: %q, %v", got, err)
		}
	}

	// The stall: no heartbeat for longer than FenceAfter.
	time.Sleep(fence + 200*time.Millisecond)

	echo.send(t, "queued")
	echo.wantClosed(t, "a frame sent to it")
	be.tell("push", "pushed") // the copy talks first
	push.wantClosed(t, "the copy's own frame")
	if be.saw("queued") {
		t.Error("a frame sent to a stalled host reached the stateful workload's copy")
	}
	stateless.send(t, "after")
	if got, err := stateless.recv(); err != nil || got != "after" {
		t.Errorf("stateless workload after the stall: %q, %v, want it to keep serving", got, err)
	}
}

// stallEchoBackend stands in for workerd: it upgrades any request and
// echoes lines back; tell makes the connection labelled by its first line
// send a line on its own.
type stallEchoBackend struct {
	sock  string
	mu    sync.Mutex
	lines []string
	conns map[string]net.Conn
}

func newStallEchoBackend(t *testing.T) *stallEchoBackend {
	dir, err := os.MkdirTemp("", "tw-sf") // short: unix socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	be := &stallEchoBackend{sock: filepath.Join(dir, "s"), conns: map[string]net.Conn{}}
	ln, err := net.Listen("unix", be.sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
		brw.Flush()
		label := r.URL.Query().Get("label")
		be.mu.Lock()
		be.conns[label] = c
		be.mu.Unlock()
		for {
			l, err := brw.ReadString('\n')
			if err != nil {
				return
			}
			be.mu.Lock()
			be.lines = append(be.lines, strings.TrimSpace(l))
			be.mu.Unlock()
			if _, err := c.Write([]byte(l)); err != nil {
				return
			}
		}
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return be
}

func (be *stallEchoBackend) tell(label, line string) {
	be.mu.Lock()
	c := be.conns[label]
	be.mu.Unlock()
	if c != nil {
		c.Write([]byte(line + "\n"))
	}
}

func (be *stallEchoBackend) saw(line string) bool {
	be.mu.Lock()
	defer be.mu.Unlock()
	for _, l := range be.lines {
		if l == line {
			return true
		}
	}
	return false
}

type stallClient struct {
	c  net.Conn
	br *bufio.Reader
}

// upgradeStallConn opens an upgraded connection to node netdID through
// hostd's ingress; the backend knows it by label.
func upgradeStallConn(t *testing.T, srv *httptest.Server, netdID, label string) *stallClient {
	t.Helper()
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.Write([]byte("GET /?node=" + netdID + "&label=" + label + " HTTP/1.1\r\nHost: node\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n"))
	br := bufio.NewReader(c)
	res, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade via %s: %s", netdID, res.Status)
	}
	return &stallClient{c: c, br: br}
}

func (s *stallClient) send(t *testing.T, line string) {
	t.Helper()
	if _, err := s.c.Write([]byte(line + "\n")); err != nil {
		t.Fatal(err)
	}
}

// wantClosed checks that hostd closes s instead of relaying anything.
func (s *stallClient) wantClosed(t *testing.T, after string) {
	t.Helper()
	got, err := s.recv()
	var ne net.Error
	switch {
	case err == nil:
		t.Errorf("after %s, a stalled host relayed %q on an open connection of a stateful workload", after, got)
	case errors.As(err, &ne) && ne.Timeout():
		t.Errorf("after %s, a stalled host left a stateful workload's connection open", after)
	}
}

// recv reads one line; a closed connection is an error. The deadline only
// keeps a broken gate from hanging the test.
func (s *stallClient) recv() (string, error) {
	s.c.SetReadDeadline(time.Now().Add(10 * time.Second))
	l, err := s.br.ReadString('\n')
	return strings.TrimSpace(l), err
}

// TestStallFenceOpenTunnels (#769): the egress twin of
// TestStallFenceOpenConnections. A stateful workload's egress TCP tunnel
// (connect(), relayed by spliceCount) that was open before a stall closes
// at its first read or write after it: bytes the object wrote into it
// while hostd was stopped don't go out, and nothing from the far side
// reaches the object. A stateless workload's tunnel is untouched. Same
// timing as TestStallFenceOpenConnections: a real 2 s fence window.
func TestStallFenceOpenTunnels(t *testing.T) {
	t.Parallel()
	const fence = 2 * time.Second
	h, _ := ctrHost(t, func(c *Config) { c.FenceAfter = fence })
	stateful := stallWorkload(h, "dp", true)
	stateless := stallWorkload(h, "web", false)
	far := newStallTCPEcho(t)

	h.mu.Lock()
	h.lastHB = time.Now()
	h.mu.Unlock()
	out := far.tunnel(t, h, stateful, "out")      // object → far side
	in := far.tunnel(t, h, stateful, "in")        // far side → object
	keeps := far.tunnel(t, h, stateless, "keeps") // keeps going
	for _, c := range []*stallClient{out, in, keeps} {
		c.send(t, "before")
		if got, err := c.recv(); err != nil || got != "before" {
			t.Fatalf("before the stall: %q, %v", got, err)
		}
	}

	// The stall: no heartbeat for longer than FenceAfter.
	time.Sleep(fence + 200*time.Millisecond)

	out.send(t, "queued")
	out.wantClosed(t, "the object's bytes")
	far.tell("in", "pushed")
	in.wantClosed(t, "the far side's bytes")
	if far.saw("queued") {
		t.Error("bytes written into a tunnel of a stalled host went out")
	}
	keeps.send(t, "after")
	if got, err := keeps.recv(); err != nil || got != "after" {
		t.Errorf("stateless workload's tunnel after the stall: %q, %v, want it to keep going", got, err)
	}
}

// stallTCPEcho is the far side of an egress tunnel: it echoes lines back
// and knows each connection by its first line.
type stallTCPEcho struct {
	ln    net.Listener
	mu    sync.Mutex
	lines []string
	conns map[string]net.Conn
}

func newStallTCPEcho(t *testing.T) *stallTCPEcho {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	e := &stallTCPEcho{ln: ln, conns: map[string]net.Conn{}}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				br := bufio.NewReader(c)
				label, err := br.ReadString('\n')
				if err != nil {
					return
				}
				e.mu.Lock()
				e.conns[strings.TrimSpace(label)] = c
				e.mu.Unlock()
				for {
					l, err := br.ReadString('\n')
					if err != nil {
						return
					}
					e.mu.Lock()
					e.lines = append(e.lines, strings.TrimSpace(l))
					e.mu.Unlock()
					if _, err := c.Write([]byte(l)); err != nil {
						return
					}
				}
			}()
		}
	}()
	return e
}

// tunnel opens an egress tunnel of w to e the way serveConnect relays one
// (stallFenceTunnel, then spliceCount), and returns the object's end.
func (e *stallTCPEcho) tunnel(t *testing.T, h *Host, w *workload, label string) *stallClient {
	t.Helper()
	up, err := net.Dial("tcp", e.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := up.Write([]byte(label + "\n")); err != nil {
		t.Fatal(err)
	}
	obj, hostSide := net.Pipe() // the object's end, and the end workerd hands hostd
	t.Cleanup(func() { obj.Close() })
	go spliceCount(hostSide, bufio.NewReader(hostSide), h.stallFenceTunnel(up, w))
	return &stallClient{c: obj, br: bufio.NewReader(obj)}
}

func (e *stallTCPEcho) tell(label, line string) {
	e.mu.Lock()
	c := e.conns[label]
	e.mu.Unlock()
	if c != nil {
		c.Write([]byte(line + "\n"))
	}
}

func (e *stallTCPEcho) saw(line string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, l := range e.lines {
		if l == line {
			return true
		}
	}
	return false
}
