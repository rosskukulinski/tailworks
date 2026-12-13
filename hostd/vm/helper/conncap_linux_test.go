//go:build linux

package helper

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
	"golang.org/x/sys/unix"
)

// The connection limits of the root helper (#891, security ledger
// H-vmhelper-sock-dos). The socket is world-connectable, so what a
// connection can cost the helper is bounded here: a peer that says nothing
// is dropped, the (N+1)th served connection is refused, one uid's refusals
// in flight are capped, and a request packet is bounded. None of these
// tests needs root, KVM or Firecracker: nothing past ping is asked.

// newTestServer is serveTest's server before it listens, for tests that
// set a field on it first.
func newTestServer(cfg Config, sandboxed func(pid int) bool) *Server {
	return &Server{
		cfg:       cfg,
		log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		sandboxed: sandboxed,
		conns:     map[*net.UnixConn]bool{},
		sessions:  map[string]*session{},
		bases:     map[string]*base{},
	}
}

// listenTest serves s on a temp socket until the test ends.
func listenTest(t *testing.T, s *Server) string {
	t.Helper()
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

func pingOK(t *testing.T, cn *helperapi.Conn, what string) {
	t.Helper()
	r, _, err := cn.Do(helperapi.Request{Op: "ping"}, nil, 5*time.Second)
	if err != nil || !r.OK {
		t.Fatalf("%s: ping %+v, %v; want an answer", what, r, err)
	}
}

// TestServeConnDropsSilentPeer: an allowed, unsandboxed peer that connects
// and sends nothing is hung up once the first-packet deadline passes, and
// holds no request buffer meanwhile. A peer that has spoken keeps its
// connection as long as it likes (a VM's connection idles for the VM's
// lifetime): the deadline is for the first packet only.
func TestServeConnDropsSilentPeer(t *testing.T) {
	s := newTestServer(Config{AllowedUIDs: []int{os.Getuid()}}, func(int) bool { return false })
	s.firstPacket = 300 * time.Millisecond
	sock := listenTest(t, s)

	silent := dialTest(t, sock)
	t0 := time.Now()
	if _, err := readOne(t, silent); !errors.Is(err, io.EOF) {
		t.Fatalf("a silent peer: %v, want the helper to hang up after %v", err, s.firstPacket)
	}
	if d := time.Since(t0); d < s.firstPacket/2 {
		t.Fatalf("hung up after %v, before the %v deadline", d, s.firstPacket)
	}

	cn, err := helperapi.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer cn.Close()
	pingOK(t, cn, "first ping")
	time.Sleep(3 * s.firstPacket)
	pingOK(t, cn, "ping after idling past the first-packet deadline")
}

// TestServeConnCapsConnections: with MaxConns 2, two connections are
// served and the third is refused with capacity (through the client, as a
// helper error, not a reset); when one of the two hangs up, the next is
// served again.
func TestServeConnCapsConnections(t *testing.T) {
	sock := serveTest(t, Config{AllowedUIDs: []int{os.Getuid()}, MaxConns: 2}, func(int) bool { return false })
	var held []*helperapi.Conn
	for i := 0; i < 2; i++ {
		cn, err := helperapi.Dial(sock)
		if err != nil {
			t.Fatal(err)
		}
		defer cn.Close()
		pingOK(t, cn, "connection within the cap")
		held = append(held, cn)
	}
	if _, err := helperapi.Ping(sock); !helperapi.IsCode(err, helperapi.CodeCapacity) {
		t.Fatalf("the (N+1)th connection: %v, want a %s refusal", err, helperapi.CodeCapacity)
	}
	if _, err := helperapi.Ping(sock); !helperapi.IsCode(err, helperapi.CodeCapacity) {
		t.Fatalf("a refused connection took a slot: the next ping got %v, want a %s refusal", err, helperapi.CodeCapacity)
	}
	held[0].Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		r, err := helperapi.Ping(sock)
		if err == nil && r.OK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after one connection closed, ping: %+v, %v; want the slot back", r, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestServeConnCapsRefusalsPerUID: a uid that is not allowed is refused
// (with the reason, drained for a moment so the client reads it), but only
// maxRefusingPerUID of its refusals are in flight at once: the next
// connection is closed without a word, so a flood of them holds no more
// goroutines than that, and the sandbox check never runs for it. When they
// hang up, refusals resume.
func TestServeConnCapsRefusalsPerUID(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root is always allowed")
	}
	sock := serveTest(t, Config{}, func(int) bool {
		t.Error("the sandbox check ran for a uid that is not allowed")
		return false
	})
	var silent []*net.UnixConn
	for i := 0; i < maxRefusingPerUID; i++ {
		c := dialTest(t, sock)
		r, err := readOne(t, c)
		if err != nil || r.Code != helperapi.CodeUnauthorized {
			t.Fatalf("refusal %d: %+v, %v", i, r, err)
		}
		silent = append(silent, c)
	}
	over := dialTest(t, sock)
	if r, err := readOne(t, over); !errors.Is(err, io.EOF) {
		t.Fatalf("over the per-uid refusals in flight: %+v, %v; want a bare hang-up", r, err)
	}
	for _, c := range silent {
		c.Close()
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		r, err := readOne(t, dialTest(t, sock))
		if err == nil && r.Code == helperapi.CodeUnauthorized && strings.Contains(r.Error, "uid") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after the refused peers hung up: %+v, %v; want refusals again", r, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestReadRequestBounded: the helper reads a request into a buffer of
// MaxRequest bytes, far below the 1 MiB a response may be; a larger packet
// is refused as a bad request (the kernel truncates it, and the helper
// sees the mark) and its fds are not kept. A request that fits is read.
func TestReadRequestBounded(t *testing.T) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	hf := os.NewFile(uintptr(fds[0]), "helper")
	defer hf.Close()
	hc, err := net.FileConn(hf)
	if err != nil {
		t.Fatal(err)
	}
	defer hc.Close()
	helper := hc.(*net.UnixConn)
	peer := fds[1]
	defer unix.Close(peer)

	big := []byte(`{"op":"ping","start":{"name":"` + strings.Repeat("x", helperapi.MaxRequest) + `"}}`)
	if err := unix.Send(peer, big, 0); err != nil {
		t.Fatalf("send %d bytes: %v (raise the socket's send buffer)", len(big), err)
	}
	if req, got, err := helperapi.ReadRequest(helper); err == nil || len(got) != 0 {
		t.Fatalf("a %d-byte request was read as %+v (fds %v, err %v); want a bad-request error", len(big), req, got, err)
	}
	if err := unix.Send(peer, []byte(`{"op":"ping"}`), 0); err != nil {
		t.Fatal(err)
	}
	req, got, err := helperapi.ReadRequest(helper)
	if err != nil || req.Op != "ping" || len(got) != 0 {
		t.Fatalf("after the oversized packet, a ping: %+v, %v, %v", req, got, err)
	}
}
