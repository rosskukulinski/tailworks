package hostd

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// The stall fence on open connections (#572).
//
// stallFenced gates each new request of a stateful workload, but frames on
// a connection that was already upgraded (a WebSocket) are not requests:
// httputil.ReverseProxy copies them both ways without asking. A host that
// was stopped past its lease (SIGSTOP of hostd alone: workerd kept running)
// resumes with the client's frames queued in its netstack, and relayed them
// to the old copy, which answered at the old epoch, in the ~100 ms before
// its first heartbeat brought the revoke and undeploy reset the node's
// flows (closeNodes). So a stateful workload's upgraded connections ask the
// same gate on every read and write, and close when it is shut.
//
// The check is cheap on the normal path: a pass holds until the last
// heartbeat is FenceAfter old (stallFence's until), and until then a read
// or write costs one monotonic clock read. The clock read comes after the
// read returns, so frames that waited out a stall are judged at resume.

// stallFenceEpoch is the monotonic origin of stallConn.until.
var stallFenceEpoch = time.Now()

// stallFenceUpgrades wraps w so that a connection hijacked from it (a
// protocol upgrade) is closed once w's workload is stall-fenced. Stateless
// workloads (and hosts without a fence) get w back unchanged.
func (h *Host) stallFenceUpgrades(w http.ResponseWriter, wl *workload) http.ResponseWriter {
	if h.cfg.FenceAfter <= 0 || !wl.fences() {
		return w
	}
	return &stallFenceWriter{ResponseWriter: w, h: h, wl: wl}
}

type stallFenceWriter struct {
	http.ResponseWriter
	h  *Host
	wl *workload
}

// Unwrap lets http.ResponseController reach the other optional interfaces.
func (s *stallFenceWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *stallFenceWriter) Flush() { http.NewResponseController(s.ResponseWriter).Flush() }

func (s *stallFenceWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, brw, err := http.NewResponseController(s.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	sc := &stallConn{Conn: c, h: s.h, wl: s.wl}
	if brw.Writer.Buffered() == 0 { // the upgrade's response headers go through the gate too
		brw.Writer = bufio.NewWriter(sc)
	}
	return sc, brw, nil
}

// errStallFenced is what a read or write of a fenced connection returns.
var errStallFenced = errors.New("connection closed: the workload is fenced (no fresh heartbeat to mgmt)")

// stallConn is an open connection of a stateful workload: an upgraded
// ingress connection, or an egress TCP tunnel.
type stallConn struct {
	net.Conn
	h     *Host
	wl    *workload
	until atomic.Int64 // ns since stallFenceEpoch: passes without asking until then
	once  sync.Once
}

// fenced reports whether c must close now (and closes it).
func (c *stallConn) fenced() bool {
	if time.Since(stallFenceEpoch) < time.Duration(c.until.Load()) {
		return false
	}
	until, why := c.h.stallFence(c.wl)
	if why == "" {
		if !until.IsZero() {
			c.until.Store(int64(until.Sub(stallFenceEpoch)))
		}
		return false
	}
	c.once.Do(func() {
		c.h.log.Warn("closing an open connection of a fenced workload", "workload", c.wl.name, "why", why)
		c.Conn.Close()
	})
	return true
}

func (c *stallConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.fenced() {
		return 0, errStallFenced // dropped: it reaches no copy past its fence
	}
	return n, err
}

func (c *stallConn) Write(p []byte) (int, error) {
	if c.fenced() {
		return 0, errStallFenced
	}
	return c.Conn.Write(p)
}

// stallFenceTunnel wraps up, an egress TCP tunnel of wl that netd dialled
// (connect() in connect.go, the Node tier's CONNECT in node.go), so that it
// closes once wl is stall-fenced (#769). holdEgress refuses a new tunnel
// then, but one that was already open kept relaying: bytes an object wrote
// into it while hostd was stopped went out on resume, before the first
// heartbeat brought the revoke. Stateless workloads get up back unchanged.
func (h *Host) stallFenceTunnel(up net.Conn, wl *workload) net.Conn {
	if h.cfg.FenceAfter <= 0 || !wl.fences() {
		return up
	}
	return &stallConn{Conn: up, h: h, wl: wl}
}

// CloseWrite half-closes as the wrapped connection does (splice); one
// that can't is closed.
func (c *stallConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return c.Conn.Close()
}
