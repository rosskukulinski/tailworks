//go:build linux || darwin

package helperapi_test

import (
	"slices"
	"syscall"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
	"golang.org/x/sys/unix"
)

// FuzzParseRights: on any control-message bytes ParseRights never panics,
// an intact SCM_RIGHTS message yields exactly the descriptors it carries,
// and every descriptor handed back is close-on-exec (a passed fd must
// never leak into the next VM's jailer). The descriptors are dups made
// here without CLOEXEC; mutated bytes may name any fd number, on which
// the parser sets a flag at most. The seed 5aaa0f902bfb89f9 (a data length
// that is not a multiple of 4, which the kernel never writes) made
// syscall.ParseUnixRights panic (issue #1013); a panic fails the run.
func FuzzParseRights(f *testing.F) {
	f.Add([]byte{}, uint8(1), -1, byte(0))
	f.Add([]byte("junk"), uint8(0), -1, byte(0))
	f.Add([]byte{}, uint8(3), -1, byte(0))
	f.Add([]byte{}, uint8(2), 0, byte(0xff))  // the length word
	f.Add([]byte{}, uint8(2), 8, byte(0x01))  // the level
	f.Add([]byte{}, uint8(1), 16, byte(0x01)) // an fd number
	f.Add([]byte{1, 0, 0, 0, 0, 0, 0, 0}, uint8(1), -1, byte(0))
	f.Fuzz(func(t *testing.T, extra []byte, nfds uint8, flip int, x byte) {
		n := int(nfds % 5)
		fds := make([]int, n)
		for i := range fds {
			p := make([]int, 2)
			if err := syscall.Pipe(p); err != nil {
				t.Fatal(err)
			}
			d, err := syscall.Dup(p[0]) // dup never sets CLOEXEC
			syscall.Close(p[0])
			syscall.Close(p[1])
			if err != nil {
				t.Fatal(err)
			}
			if flags, err := unix.FcntlInt(uintptr(d), unix.F_GETFD, 0); err != nil || flags&unix.FD_CLOEXEC != 0 {
				t.Fatalf("test fd %d starts with CLOEXEC (%v)", d, err)
			}
			fds[i] = d
		}
		defer func() {
			for _, fd := range fds {
				syscall.Close(fd)
			}
		}()
		var oob []byte
		if n > 0 {
			oob = syscall.UnixRights(fds...)
		}
		intact := len(extra) == 0
		oob = append(oob, extra...)
		if flip >= 0 && flip < len(oob) && x != 0 {
			oob[flip] ^= x
			intact = false
		}
		got := helperapi.ParseRights(oob)
		if intact && !slices.Equal(got, fds) {
			t.Fatalf("ParseRights of an intact message with %d fds returned %v, want %v", n, got, fds)
		}
		for _, fd := range got {
			if !slices.Contains(fds, fd) {
				continue
			}
			flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
			if err != nil || flags&unix.FD_CLOEXEC == 0 {
				t.Fatalf("fd %d came back without FD_CLOEXEC (flags %#x, %v)", fd, flags, err)
			}
		}
	})
}
