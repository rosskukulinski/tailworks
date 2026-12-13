//go:build linux

package helper

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
)

// serveTest runs a helper on a temp socket without root, KVM or
// Firecracker: only ping is ever asked of it, and the refusals under test
// come before any request is read. sandboxed stands in for the sandbox
// marks check.
func serveTest(t *testing.T, cfg Config, sandboxed func(pid int) bool) string {
	t.Helper()
	s := &Server{
		cfg:       cfg,
		log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		sandboxed: sandboxed,
		conns:     map[*net.UnixConn]bool{},
		sessions:  map[string]*session{},
		bases:     map[string]*base{},
	}
	sock := filepath.Join(t.TempDir(), "h.sock")
	ln, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: sock, Net: "unixpacket"})
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(ln)
	t.Cleanup(func() {
		ln.Close()
		s.Close()
	})
	return sock
}

func dialTest(t *testing.T, sock string) *net.UnixConn {
	t.Helper()
	c, err := net.DialUnix("unixpacket", nil, &net.UnixAddr{Name: sock, Net: "unixpacket"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// readOne reads the next packet (within 5 s). err is io.EOF when the helper
// has hung up.
func readOne(t *testing.T, c *net.UnixConn) (r helperapi.Response, err error) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 1<<16)
	n, err := c.Read(buf)
	if err != nil {
		return r, err
	}
	if n == 0 {
		return r, io.EOF
	}
	if err := json.Unmarshal(buf[:n], &r); err != nil {
		t.Fatalf("helper sent %q: %v", buf[:n], err)
	}
	return r, nil
}

// wantRefusal: the next packet is an unauthorized refusal naming what, and
// the helper hangs up right after it.
func wantRefusal(t *testing.T, c *net.UnixConn, what string) {
	t.Helper()
	r, err := readOne(t, c)
	if err != nil {
		t.Fatalf("no refusal before any request was sent: %v", err)
	}
	if r.OK || r.Code != helperapi.CodeUnauthorized || !strings.Contains(r.Error, what) {
		t.Fatalf("got %+v, want an %s refusal mentioning %q", r, helperapi.CodeUnauthorized, what)
	}
	if _, err := readOne(t, c); !errors.Is(err, io.EOF) {
		t.Fatalf("after the refusal: %v, want the helper to hang up", err)
	}
}

// TestServeConnRefusesSandboxedPeer: a peer whose uid is allowed is still
// refused, before it sends anything, when it carries a sandbox's marks
// (security ledger H-vmhelper-tenant-reach). The client reports that
// refusal. An allowed peer without the marks is served.
func TestServeConnRefusesSandboxedPeer(t *testing.T) {
	cfg := Config{AllowedUIDs: []int{os.Getuid()}}

	sock := serveTest(t, cfg, func(int) bool { return true })
	wantRefusal(t, dialTest(t, sock), "sandboxed")
	if _, err := helperapi.Ping(sock); !helperapi.IsCode(err, helperapi.CodeUnauthorized) {
		t.Fatalf("Ping through the client: %v, want the %s refusal", err, helperapi.CodeUnauthorized)
	}

	sock = serveTest(t, cfg, func(int) bool { return false })
	r, err := helperapi.Ping(sock)
	if err != nil || !r.OK || r.Version != helperapi.Version || r.UID != os.Getuid() {
		t.Fatalf("an allowed, unsandboxed peer: %+v, %v; want a ping answer", r, err)
	}
}

// TestServeConnRefusesBeforeRead: a uid that is not allowed is refused
// before the helper reads a request (#891), and before the sandbox check
// runs. Through the client the refusal, not a broken pipe or a bare
// hang-up, is what comes back, whichever arrives first.
func TestServeConnRefusesBeforeRead(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root is always allowed")
	}
	var judged atomic.Bool
	sock := serveTest(t, Config{}, func(int) bool { judged.Store(true); return false })
	wantRefusal(t, dialTest(t, sock), "uid")
	if judged.Load() {
		t.Error("the sandbox check ran for a uid that is not allowed; the uid check comes first")
	}
	for i := 0; i < 20; i++ {
		if _, err := helperapi.Ping(sock); !helperapi.IsCode(err, helperapi.CodeUnauthorized) {
			t.Fatalf("Ping %d through the client: %v, want the %s refusal", i, err, helperapi.CodeUnauthorized)
		}
	}
}
