//go:build linux

package helperapi_test

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
	"golang.org/x/sys/unix"
)

// seqpacketPair is a connected SOCK_SEQPACKET pair as the helper has one:
// the client end as a raw descriptor for sendmsg(2), the server end as the
// helper reads it.
func seqpacketPair(t *testing.T) (client int, server *net.UnixConn) {
	t.Helper()
	sp, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	fl := os.NewFile(uintptr(sp[1]), "sp")
	c, err := net.FileConn(fl)
	fl.Close()
	if err != nil {
		unix.Close(sp[0])
		t.Fatal(err)
	}
	t.Cleanup(func() {
		unix.Close(sp[0])
		c.Close()
	})
	return sp[0], c.(*net.UnixConn)
}

// devNull opens a descriptor to pass, closed when the test ends.
func devNull(t *testing.T) int {
	t.Helper()
	fd, err := unix.Open(os.DevNull, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(fd) })
	return fd
}

// A packet the helper does not accept leaves no descriptor open (issue
// #1021). An empty packet that carries SCM_RIGHTS, the seed
// testdata/fuzz/FuzzReadRequest/empty-packet-with-rights (Go's writers
// never send one; sendmsg(2) can), is a malformed request, not the peer
// hanging up: ReadRequest returns an error that is not EOF, hands back no
// descriptor, and the ones the kernel installed are closed. A packet that
// is not a request is refused the same way. The peer closing still reads
// as EOF, and an accepted request still comes with exactly its
// descriptors, close-on-exec.
func TestReadRequestRefusesEmptyPacketWithRights(t *testing.T) {
	for _, tc := range []struct {
		name, pkt, wantErr string
		nfds               int
	}{
		{"empty packet, one descriptor (the seed)", "", "empty, with 1 descriptors", 1},
		{"empty packet, three descriptors", "", "empty, with 3 descriptors", 3},
		{"not a request, two descriptors", "not json", "bad request", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, server := seqpacketPair(t)
			passed := make([]int, tc.nfds)
			for i := range passed {
				passed[i] = devNull(t)
			}
			before := openFDs(t)
			if err := sendRaw(client, []byte(tc.pkt), syscall.UnixRights(passed...)); err != nil {
				t.Fatal(err)
			}
			req, fds, err := helperapi.ReadRequest(server)
			if err == nil || errors.Is(err, io.EOF) || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("ReadRequest = %+v, %v, %v; want an error with %q, not EOF", req, fds, err, tc.wantErr)
			}
			if len(fds) != 0 {
				t.Fatalf("the error came with descriptors %v", fds)
			}
			if after := openFDs(t); !slices.Equal(after, before) {
				t.Fatalf("descriptors changed across a refused packet: %v -> %v", before, after)
			}
		})
	}
	t.Run("peer closed", func(t *testing.T) {
		client, server := seqpacketPair(t)
		if err := unix.Shutdown(client, unix.SHUT_WR); err != nil {
			t.Fatal(err)
		}
		_, fds, err := helperapi.ReadRequest(server)
		if !errors.Is(err, io.EOF) || len(fds) != 0 {
			t.Fatalf("ReadRequest after the peer closed = %v, %v; want EOF and no descriptors", fds, err)
		}
	})
	t.Run("accepted", func(t *testing.T) {
		client, server := seqpacketPair(t)
		passed := []int{devNull(t), devNull(t)}
		before := openFDs(t)
		if err := sendRaw(client, []byte(`{"op":"attach","attach":{"name":"t/w","epoch":1,"key":"AA=="}}`), syscall.UnixRights(passed...)); err != nil {
			t.Fatal(err)
		}
		req, fds, err := helperapi.ReadRequest(server)
		if err != nil || req.Op != "attach" || len(fds) != 2 {
			t.Fatalf("ReadRequest = %+v, %v, %v; want an attach with 2 descriptors", req, fds, err)
		}
		for _, fd := range fds {
			flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
			if err != nil || flags&unix.FD_CLOEXEC == 0 {
				t.Fatalf("received fd %d without FD_CLOEXEC (flags %#x, %v)", fd, flags, err)
			}
			unix.Close(fd)
		}
		if after := openFDs(t); !slices.Equal(after, before) {
			t.Fatalf("descriptors changed across an accepted request: %v -> %v", before, after)
		}
	})
}

// The hostd side closes a refused packet's descriptors too: an empty packet
// with rights from the helper ends the connection with nothing left open,
// and Do reports why.
func TestConnReadRefusesEmptyPacketWithRights(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "helper.sock")
	ln, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: sock, Net: "unixpacket"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cn, err := helperapi.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer cn.Close()
	srv, err := ln.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	passed := devNull(t)
	before := openFDs(t)
	rc, err := srv.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var serr error
	if err := rc.Control(func(fd uintptr) { serr = sendRaw(int(fd), nil, syscall.UnixRights(passed)) }); err != nil || serr != nil {
		t.Fatal(err, serr)
	}
	select {
	case <-cn.Closed():
	case <-time.After(10 * time.Second):
		t.Fatal("the client kept the connection after an empty packet with rights")
	}
	if after := openFDs(t); !slices.Equal(after, before) {
		t.Fatalf("descriptors changed across the refused packet: %v -> %v", before, after)
	}
	if _, _, err := cn.Do(helperapi.Request{Op: "ping"}, nil, time.Second); err == nil || !strings.Contains(err.Error(), "empty, with 1 descriptors") {
		t.Fatalf("Do after the refused packet: %v", err)
	}
}
