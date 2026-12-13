//go:build linux

package helperapi_test

import (
	"net"
	"os"
	"runtime"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"unsafe"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
	"golang.org/x/sys/unix"
)

// openFDs lists this process's open descriptors.
func openFDs(t *testing.T) []int {
	t.Helper()
	ents, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	var fds []int
	for _, e := range ents {
		if n, err := strconv.Atoi(e.Name()); err == nil {
			fds = append(fds, n)
		}
	}
	slices.Sort(fds)
	return fds
}

// FuzzReadRequest: the helper's packet reader on a SOCK_SEQPACKET pair, as
// in production, fed with sendmsg(2) directly (what any process with
// hostd's uid can send; Go's own WriteMsgUnix never sends an empty packet
// with rights). Whatever arrives, ReadRequest never panics; a packet that
// is not a Request is refused and every descriptor that travelled with it
// is closed (counted on /proc/self/fd: a refused request leaks nothing
// into the root helper); a packet that decodes hands back exactly the
// descriptors sent, all close-on-exec. The seed empty-packet-with-rights
// read as EOF with its descriptor left open (issue #1021); a leak fails
// the run.
func FuzzReadRequest(f *testing.F) {
	f.Add([]byte(`{"op":"start","start":{"name":"vm","memMiB":256}}`), uint8(5))
	f.Add([]byte(`{"op":"ping"}`), uint8(0))
	f.Add([]byte(`not json`), uint8(2))
	f.Add([]byte(``), uint8(1))
	f.Add([]byte(``), uint8(0))
	f.Add([]byte(`{"op":"kill"}`), uint8(3))
	f.Add([]byte(`[]`), uint8(4))
	f.Fuzz(func(t *testing.T, pkt []byte, nfds uint8) {
		n := int(nfds % 6)
		sp, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		client := sp[0]
		defer unix.Close(client)
		fl := os.NewFile(uintptr(sp[1]), "sp")
		c, err := net.FileConn(fl)
		fl.Close()
		if err != nil {
			t.Fatal(err)
		}
		server := c.(*net.UnixConn)
		defer server.Close()
		passed := make([]int, n)
		for i := range passed {
			fd, err := unix.Open(os.DevNull, unix.O_RDONLY|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			passed[i] = fd
		}
		defer func() {
			for _, fd := range passed {
				unix.Close(fd)
			}
		}()
		var oob []byte
		if n > 0 {
			oob = syscall.UnixRights(passed...)
		}
		before := openFDs(t)
		if err := sendRaw(client, pkt, oob); err != nil {
			t.Fatalf("send %d bytes with %d fds: %v", len(pkt), n, err)
		}
		req, got, err := helperapi.ReadRequest(server)
		if err != nil {
			if len(got) != 0 {
				t.Fatalf("an error (%v) came with %d descriptors", err, len(got))
			}
			if after := openFDs(t); !slices.Equal(after, before) {
				leaked := slices.DeleteFunc(slices.Clone(after), func(fd int) bool { return slices.Contains(before, fd) })
				for _, fd := range leaked {
					unix.Close(fd)
				}
				t.Fatalf("a refused %d-byte packet with %d fds left %d descriptors open in the helper: %v (issue #1021)", len(pkt), n, len(leaked), leaked)
			}
			return
		}
		if len(got) != n {
			t.Fatalf("request %+v came with %d descriptors, want %d", req, len(got), n)
		}
		for _, fd := range got {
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

// sendRaw is sendmsg(2) with p as the only iovec (none when p is empty)
// and oob as the control message. Go's WriteMsgUnix and SendmsgN put a
// dummy byte into an otherwise empty packet; a client in another language
// need not, and the kernel delivers the empty packet with its rights.
func sendRaw(fd int, p, oob []byte) error {
	var msg unix.Msghdr
	var iov unix.Iovec
	if len(p) > 0 {
		iov.Base = &p[0]
		iov.SetLen(len(p))
		msg.Iov = &iov
		msg.SetIovlen(1)
	}
	if len(oob) > 0 {
		msg.Control = &oob[0]
		msg.SetControllen(len(oob))
	}
	_, _, errno := unix.Syscall(unix.SYS_SENDMSG, uintptr(fd), uintptr(unsafe.Pointer(&msg)), 0)
	runtime.KeepAlive(p)
	runtime.KeepAlive(oob)
	if errno != 0 {
		return errno
	}
	return nil
}
