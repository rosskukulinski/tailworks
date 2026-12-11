package shutconn

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

// inheritAccepted accepts one conn on ln (as dialed by the returned client)
// and dups its fd, as a child forked between accept and the close-on-exec
// fcntl would hold it (#784). The dup is closed at test end.
func inheritAccepted(t *testing.T, ln net.Listener) (srv, cli net.Conn) {
	t.Helper()
	cli, err := net.Dial(ln.Addr().Network(), ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cli.Close() })
	srv, err = ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	rc, err := srv.(syscall.Conn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	dup := -1
	rc.Control(func(fd uintptr) { dup, err = syscall.Dup(int(fd)) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Close(dup) })
	return srv, cli
}

// readEOF reads from c until EOF or the deadline.
func readEOF(c net.Conn, d time.Duration) error {
	c.SetReadDeadline(time.Now().Add(d))
	_, err := io.Copy(io.Discard, c)
	if err == nil {
		return io.EOF
	}
	return err
}

func listeners(t *testing.T) map[string]net.Listener {
	t.Helper()
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// A short path: sun_path is 104 bytes on macOS, and t.TempDir can be longer.
	dir, err := os.MkdirTemp("", "shutconn")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	unix, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tcp.Close(); unix.Close() })
	return map[string]net.Listener{"tcp": tcp, "unix": unix}
}

// TestInheritedSocketHalfOpen reproduces the symptom: with another holder
// of the accepted socket, a plain Close leaves the peer waiting. Not
// getting EOF within the bound is the behaviour under test (a loaded
// runner can only make the read wait longer).
func TestInheritedSocketHalfOpen(t *testing.T) {
	for name, ln := range listeners(t) {
		t.Run(name, func(t *testing.T) {
			srv, cli := inheritAccepted(t, ln)
			srv.Close()
			var ne net.Error
			if err := readEOF(cli, 300*time.Millisecond); !errors.As(err, &ne) || !ne.Timeout() {
				t.Fatalf("plain Close with an inherited copy: read = %v, want a timeout (half-open)", err)
			}
		})
	}
}

// TestListenerEndsInheritedConn: a conn from Listener ends promptly on
// Close even though another holder keeps the socket.
func TestListenerEndsInheritedConn(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Listener wraps only on macOS (Linux accepts with SOCK_CLOEXEC)")
	}
	for name, ln := range listeners(t) {
		t.Run(name, func(t *testing.T) {
			srv, cli := inheritAccepted(t, Listener(ln))
			if _, ok := srv.(*conn); !ok {
				t.Fatalf("Listener returned a %T, want *conn", srv)
			}
			srv.Close()
			if err := readEOF(cli, 10*time.Second); err != io.EOF {
				t.Fatalf("read after Close = %v, want EOF", err)
			}
		})
	}
}

// TestCloseEndsInheritedConn: Close (for conns not from Listener) does the
// same, on every OS.
func TestCloseEndsInheritedConn(t *testing.T) {
	ln := listeners(t)["unix"]
	srv, cli := inheritAccepted(t, ln)
	if err := Close(srv); err != nil {
		t.Fatal(err)
	}
	if err := readEOF(cli, 10*time.Second); err != io.EOF {
		t.Fatalf("read after Close = %v, want EOF", err)
	}
}

// TestConnKeepsHalfClose: CloseWrite still half-closes (proxies rely on
// it), and Close after it is fine.
func TestConnKeepsHalfClose(t *testing.T) {
	ln := listeners(t)["tcp"]
	srv, cli := inheritAccepted(t, ln)
	c := Conn(srv)
	if err := c.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if err := readEOF(cli, 10*time.Second); err != io.EOF {
		t.Fatalf("read after CloseWrite = %v, want EOF", err)
	}
	if _, err := cli.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("read after CloseWrite = %q, %v; want ping", buf, err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	c.Close() // a second Close is harmless
}
