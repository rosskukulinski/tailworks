//go:build linux || darwin

package helperapi_test

import (
	"os"
	"slices"
	"syscall"
	"testing"
	"unsafe"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
)

// rightsFDs opens n descriptors to put in a test's control messages.
func rightsFDs(t *testing.T, n int) []int {
	t.Helper()
	fds := make([]int, n)
	for i := range fds {
		f, err := os.Open(os.DevNull)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		fds[i] = int(f.Fd())
	}
	return fds
}

// setCmsgLen sets the length word of the control message at the start of
// oob.
func setCmsgLen(oob []byte, n int) {
	(*syscall.Cmsghdr)(unsafe.Pointer(&oob[0])).SetLen(n)
}

// ParseRights is total on any control-message bytes (issue #1013): a
// rights message whose data length is not a multiple of the descriptor
// size, which the kernel never writes, is skipped instead of making
// syscall.ParseUnixRights index past its data, and the intact messages
// around it still yield exactly their descriptors.
func TestParseRightsSkipsMalformedLength(t *testing.T) {
	fds := rightsFDs(t, 3)
	intact := syscall.UnixRights(fds...)
	if got := helperapi.ParseRights(intact); !slices.Equal(got, fds) {
		t.Fatalf("intact message: got %v, want %v", got, fds)
	}

	// The fuzzer's seed (testdata/fuzz/FuzzParseRights/5aaa0f902bfb89f9):
	// three descriptors' rights, a byte appended, and the length word's low
	// byte flipped, so the message claims 13 bytes of data.
	seed := append(slices.Clone(intact), '0')
	seed[0] ^= 0x01
	if got := helperapi.ParseRights(seed); len(got) != 0 {
		t.Fatalf("seed: got %v from a message of 13 data bytes", got)
	}

	// Every data length up to four descriptors, each in a buffer of exactly
	// its message's space (what the kernel would write): whole descriptors
	// are taken, any other length is skipped.
	for data := 0; data < 16; data++ {
		oob := make([]byte, syscall.CmsgSpace(data))
		copy(oob, intact)
		setCmsgLen(oob, syscall.CmsgLen(data))
		got := helperapi.ParseRights(oob)
		if data%4 != 0 {
			if len(got) != 0 {
				t.Fatalf("data length %d: got %v, want none", data, got)
			}
			continue
		}
		if want := fds[:data/4]; !slices.Equal(got, want) {
			t.Fatalf("data length %d: got %v, want %v", data, got, want)
		}
	}

	// A malformed message does not hide the intact one after it: the first
	// claims 11 of its 12 data bytes, the second carries one descriptor.
	oob := slices.Clone(intact)
	setCmsgLen(oob, syscall.CmsgLen(11))
	oob = append(oob, syscall.UnixRights(fds[2])...)
	if got := helperapi.ParseRights(oob); !slices.Equal(got, []int{fds[2]}) {
		t.Fatalf("malformed then intact: got %v, want [%d]", got, fds[2])
	}
}
