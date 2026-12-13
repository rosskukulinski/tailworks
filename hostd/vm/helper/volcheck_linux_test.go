//go:build linux

package helper

import (
	"errors"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
	"golang.org/x/sys/unix"
)

// TestStartChecksVolumeFirst (#1009): start refuses a bad volume with
// bad_request before it takes a slot, so before any netns, chroot or
// vsock listener exists. The Server has no slots: a request that gets
// past the field checks fails with capacity instead. Runs without KVM or
// root.
func TestStartChecksVolumeFirst(t *testing.T) {
	good := func() *helperapi.Volume {
		return &helperapi.Volume{Name: "t/w", Epoch: 1, Key: make([]byte, 32)}
	}
	start := func(v *helperapi.Volume) error {
		t.Helper()
		fds := make([]int, 5)
		for i := range fds {
			fd, err := unix.Open("/dev/null", unix.O_RDONLY|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			fds[i] = fd // start closes them
		}
		req := &helperapi.StartRequest{MemMiB: 128, VCPUs: 1, MTU: 1500,
			GuestCID: 3, VsockPort: 1024, GuestMAC: "02:00:00:00:00:01", Volume: v}
		_, _, _, err := (&Server{}).start(nil, 1000, req, fds)
		return err
	}

	var he *helperapi.Err
	if err := start(good()); !errors.As(err, &he) || he.Code != helperapi.CodeCapacity {
		t.Fatalf("good volume: got %v, want a %s refusal from allocSlot", err, helperapi.CodeCapacity)
	}
	for name, mod := range map[string]func(*helperapi.Volume){
		"31-byte key":   func(v *helperapi.Volume) { v.Key = v.Key[:31] },
		"33-byte key":   func(v *helperapi.Volume) { v.Key = append(v.Key, 0) },
		"no key":        func(v *helperapi.Volume) { v.Key = nil },
		"empty name":    func(v *helperapi.Volume) { v.Name = "" },
		"NUL in name":   func(v *helperapi.Volume) { v.Name = "t/\x00w" },
		"newline name":  func(v *helperapi.Volume) { v.Name = "t/w\n" },
		"257-byte name": func(v *helperapi.Volume) { v.Name = strings.Repeat("n", 257) },
	} {
		v := good()
		mod(v)
		wantBadRequest(t, name, start(v))
		wantBadRequest(t, name+": checkVolume", checkVolume(v))
	}
	if err := checkVolume(&helperapi.Volume{Name: strings.Repeat("n", 256), Key: make([]byte, 32)}); err != nil {
		t.Errorf("256-byte name refused: %v", err)
	}
}
