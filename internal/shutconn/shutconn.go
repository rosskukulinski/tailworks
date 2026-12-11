// Package shutconn closes accepted connections with shutdown(2) before
// close(2), so the peer sees EOF even when a forked child holds a copy of
// the socket (#784).
//
// On macOS, Go's accept sets close-on-exec in a second syscall, without
// holding syscall.ForkLock. A child forked in that gap (hostd and tw dev
// start workerd and node processes all the time) inherits the accepted
// socket. close only drops the accepting process's descriptor; the socket
// stays open, and the peer gets no EOF or EPIPE, until that child exits.
// shutdown acts on the socket itself, whoever else holds a descriptor for
// it. Linux accepts with accept4(SOCK_CLOEXEC) and isn't affected.
//
// Use Listener on every OS-socket listener (not tsnet's) in a process that
// starts children, at least where the peer is tenant code or long-lived.
package shutconn

import (
	"io"
	"net"
	"syscall"
)

// Close shuts c down (both directions) and closes it.
func Close(c net.Conn) error {
	shutdown(c)
	return c.Close()
}

// Listener returns ln, wrapped on macOS so that closing an accepted conn
// shuts it down first. Elsewhere it returns ln unchanged.
func Listener(ln net.Listener) net.Listener {
	if !wrapListeners {
		return ln
	}
	return &listener{Listener: ln}
}

// Conn wraps c so that its Close shuts it down first (on every OS).
func Conn(c net.Conn) net.Conn {
	return &conn{Conn: c}
}

type listener struct{ net.Listener }

func (l *listener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return Conn(c), nil
}

// conn keeps the half-close and raw-fd methods of the conn it wraps:
// proxies call CloseWrite, and net/http lingers with it before closing.
type conn struct{ net.Conn }

func (c *conn) Close() error { return Close(c.Conn) }

func (c *conn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return c.Close()
}

func (c *conn) CloseRead() error {
	if cr, ok := c.Conn.(interface{ CloseRead() error }); ok {
		return cr.CloseRead()
	}
	return c.Close()
}

func (c *conn) SyscallConn() (syscall.RawConn, error) {
	if sc, ok := c.Conn.(syscall.Conn); ok {
		return sc.SyscallConn()
	}
	return nil, syscall.EINVAL
}

// ReadFrom keeps TCPConn's sendfile path (net/http serving files).
func (c *conn) ReadFrom(r io.Reader) (int64, error) {
	if rf, ok := c.Conn.(io.ReaderFrom); ok {
		return rf.ReadFrom(r)
	}
	return io.Copy(struct{ io.Writer }{c.Conn}, r)
}

// Unwrap returns the wrapped conn.
func (c *conn) Unwrap() net.Conn { return c.Conn }
