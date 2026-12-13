//go:build linux

package helper

// Fuzz harnesses for tw-vmhelper's request validation (security/LOOP.md
// invariant I8: the root helper validates every field of every message
// from the less-trusted hostd before it acts, and fails one session, never
// the process; issue #940). Server.start on a Server with no VM slots is
// the pure validator: a request that fails a field check is refused with
// bad_request, one that passes every check reaches allocSlot and is
// refused with capacity; nothing on the host is touched either way and
// the descriptors passed with the request are closed. The oracle is an
// independent statement of the field constraints (wantStart); the helper
// must agree with it on every request. volumes.attach is checked the same
// way on a device that is not an image.

import (
	"errors"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/hostd/vm/helperapi"
	"golang.org/x/sys/unix"
)

// miss records an oracle miss: logged by default so the seed run stays
// green, fatal under TW_FUZZ_STRICT=1 (the audit's convention; the seed
// under testdata/fuzz documents the open finding).
func miss(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv("TW_FUZZ_STRICT") != "" {
		t.Fatalf(format, args...)
	}
	t.Logf(format, args...)
}

// wantStart says whether the helper must accept a start request that
// arrives with n descriptors, from the constraints in helperapi's
// documentation and the helper's own: the reason names the first one
// violated.
func wantStart(req *helperapi.StartRequest, n int) (ok bool, reason string) {
	want := 4
	if req.Volume != nil || req.Image {
		want = 5
	}
	switch {
	case req.Volume != nil && req.Image:
		return false, "a DO volume and a container image"
	case n != want:
		return false, "descriptor count"
	case req.MemMiB < 128 || req.MemMiB > 32768:
		return false, "memory outside [128, 32768] MiB"
	case req.VCPUs < 1 || req.VCPUs > 32:
		return false, "vCPUs outside [1, 32]"
	case req.MTU < 576 || req.MTU > 9000:
		return false, "MTU outside [576, 9000]"
	case req.ScratchMiB < 0 || req.ScratchMiB > 1<<20:
		return false, "scratch size"
	case req.ScratchMiB > 0 && !req.Image:
		return false, "scratch without an image"
	case req.CPUQuotaUS < 0 || req.CPUQuotaUS > req.VCPUs*100000:
		return false, "CPU quota over the vCPUs"
	case req.CPUQuotaUS > 0 && req.CPUQuotaUS < 1000:
		return false, "CPU quota under 1 ms"
	case req.Pids < 0 || req.Pids > 1<<20:
		return false, "pids"
	case req.VolumeSlot && req.Volume != nil:
		return false, "a volume and a volume slot"
	case req.Base && (!req.VolumeSlot || req.Image || req.Restore != ""):
		return false, "a base that is not a fresh pool VM"
	case req.Restore != "":
		return false, "a restore of a base this uid does not own"
	case req.GuestCID < 3 || req.VsockPort <= 0 || req.VsockPort > 65535:
		return false, "vsock CID or port"
	case strings.ContainsAny(req.BootArgs, "\n\x00") || len(req.BootArgs) > 1024:
		return false, "boot args"
	}
	if _, err := net.ParseMAC(req.GuestMAC); err != nil {
		return false, "guest MAC"
	}
	return true, ""
}

// volumeProblem names what is wrong with a volume's fields (what
// volumes.attach refuses with bad_request), or "".
func volumeProblem(v *helperapi.Volume) string {
	switch {
	case len(v.Key) != 32:
		return "a key that is not 32 bytes"
	case v.Name == "" || strings.ContainsAny(v.Name, "\n\x00") || len(v.Name) > 256:
		return "a bad name"
	}
	return ""
}

// devNullFDs returns n descriptors on /dev/null for the request to carry
// (start closes every descriptor it is given).
func devNullFDs(t *testing.T, n int) []int {
	t.Helper()
	fds := make([]int, n)
	for i := range fds {
		fd, err := unix.Open(os.DevNull, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		fds[i] = fd
	}
	return fds
}

// FuzzStartRequestValidation: for any start request, the helper's
// up-front checks accept exactly what wantStart accepts; a refusal is
// bad_request, an acceptance stops at capacity on a server with no slots
// (no netns, jail or VMM is touched); the descriptors are closed either
// way. A request whose volume fields are bad passes the up-front checks
// today (volumes.attach refuses them, after the netns and jail exist):
// gated, issue #1009.
func FuzzStartRequestValidation(f *testing.F) {
	const mac = "06:00:ac:10:00:02"
	// name, mem, vcpus, hugePages, bootArgs, mtu, mac, cid, port, volume, keyLen, volName, epoch, image, scratch, quota, pids, slot, base, restore, nfds
	f.Add("vm", 256, 1, "", "console=ttyS0", 1500, mac, 3, 1024, false, uint8(32), "", int64(0), false, 0, 0, 0, false, false, "", uint8(4))
	f.Add("vm", 256, 2, "auto", "", 1500, mac, 3, 1024, true, uint8(32), "t/w", int64(1), false, 0, 0, 0, false, false, "", uint8(5))
	f.Add("vm", 256, 2, "on", "", 1500, mac, 3, 1024, true, uint8(31), "t/w", int64(1), false, 0, 0, 0, false, false, "", uint8(5))
	f.Add("vm", 256, 2, "off", "", 1500, mac, 3, 1024, true, uint8(32), "", int64(1), false, 0, 0, 0, false, false, "", uint8(5))
	f.Add("ctr", 512, 2, "", "", 1500, mac, 3, 1024, false, uint8(0), "", int64(0), true, 512, 50000, 4096, false, false, "", uint8(5))
	f.Add("ctr", 512, 2, "", "", 1500, mac, 3, 1024, true, uint8(32), "t/w", int64(0), true, 512, 50000, 4096, false, false, "", uint8(5))
	f.Add("pool", 256, 1, "", "", 1500, mac, 3, 1024, false, uint8(0), "", int64(0), false, 0, 0, 0, true, true, "", uint8(4))
	f.Add("base", 256, 1, "", "", 1500, mac, 3, 1024, false, uint8(0), "", int64(0), false, 0, 0, 0, false, true, "", uint8(4))
	f.Add("restore", 256, 1, "", "", 1500, mac, 3, 1024, false, uint8(0), "", int64(0), false, 0, 0, 0, true, false, "tw-base1", uint8(4))
	f.Add("vm", 127, 0, "", "a\nb", 575, "not a mac", 2, 65536, false, uint8(0), "", int64(0), false, -1, -1, -1, false, false, "", uint8(0))
	f.Add("vm", 32769, 33, "", strings.Repeat("a", 1025), 9001, "", 0, 0, false, uint8(0), "", int64(0), false, 1<<20+1, 999, 1<<20+1, false, false, "", uint8(6))
	f.Add("vm", 256, 1<<60, "", "", 1500, mac, 3, 1024, false, uint8(0), "", int64(0), false, 0, 0, 0, false, false, "", uint8(4))
	f.Fuzz(func(t *testing.T, name string, mem, vcpus int, hugePages, bootArgs string, mtu int, mac string, cid, port int,
		volume bool, keyLen uint8, volName string, epoch int64, image bool, scratch, quota, pids int, slot, base bool, restore string, nfds uint8) {
		req := &helperapi.StartRequest{Name: name, MemMiB: mem, VCPUs: vcpus, HugePages: hugePages, BootArgs: bootArgs, MTU: mtu, GuestMAC: mac,
			GuestCID: cid, VsockPort: port, Image: image, ScratchMiB: scratch, CPUQuotaUS: quota, Pids: pids, VolumeSlot: slot, Base: base, Restore: restore}
		if volume {
			req.Volume = &helperapi.Volume{Name: volName, Epoch: epoch, Key: make([]byte, keyLen)}
		}
		n := int(nfds % 7)
		fds := devNullFDs(t, n)
		s := &Server{} // no slots: validation passes into a capacity refusal
		sess, resp, out, err := s.start(nil, os.Getuid(), req, fds)
		if sess != nil || out != nil || resp.OK {
			t.Fatalf("start on a server with no VM slots produced a session (%v, %d fds, ok=%v)", sess != nil, len(out), resp.OK)
		}
		var he *helperapi.Err
		if !errors.As(err, &he) {
			t.Fatalf("start returned %v, want a coded refusal", err)
		}
		accepted := he.Code == helperapi.CodeCapacity
		if !accepted && he.Code != helperapi.CodeBadRequest {
			t.Fatalf("start refused with %s (%v), want %s or %s", he.Code, err, helperapi.CodeBadRequest, helperapi.CodeCapacity)
		}
		for _, fd := range fds {
			if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err == nil {
				t.Fatalf("start left descriptor %d open", fd)
			}
		}
		want, reason := wantStart(req, n)
		switch {
		case accepted && !want:
			t.Fatalf("the helper accepted a request with %s: %+v (%d fds)", reason, req, n)
		case !accepted && want:
			t.Fatalf("the helper refused a request within the constraints: %v: %+v (%d fds)", err, req, n)
		}
		if accepted && req.Volume != nil {
			if p := volumeProblem(req.Volume); p != "" {
				miss(t, "start accepted a volume with %s; volumes.attach refuses it only after the netns and jail are built (issue #1009): %v", p, req.Volume)
			}
		}
	})
}

// FuzzVolumeAttachValidation: volumes.attach refuses a key that is not 32
// bytes or a bad name with bad_request before it looks at the image, and
// stops on an image that is not a regular file (here /dev/null) with
// volume_invalid before any lock, loop device or cryptsetup: for any field
// values, the fence table is unchanged and nothing on the host is.
func FuzzVolumeAttachValidation(f *testing.F) {
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { devNull.Close() })
	f.Add("t/w", int64(1), uint8(32), false)
	f.Add("", int64(0), uint8(32), true)
	f.Add("a\nb", int64(1), uint8(32), false)
	f.Add("x", int64(-1), uint8(31), false)
	f.Add(strings.Repeat("n", 257), int64(1), uint8(32), false)
	f.Add("\x00", int64(1), uint8(0), true)
	f.Add("\u202e", int64(1), uint8(32), true)
	f.Fuzz(func(t *testing.T, name string, epoch int64, keyLen uint8, format bool) {
		v := newVolumes("/nonexistent/tw-fuzz/volumes.json")
		req := &helperapi.Volume{Name: name, Epoch: epoch, Key: make([]byte, keyLen), Format: format}
		a, err := v.attach(devNull, req, os.Getuid(), "tw-fuzz")
		if a != nil {
			t.Fatalf("attach on %s returned an attachment: %+v", os.DevNull, a)
		}
		var he *helperapi.Err
		if !errors.As(err, &he) {
			t.Fatalf("attach returned %v, want a coded refusal", err)
		}
		switch p := volumeProblem(req); {
		case p != "" && he.Code != helperapi.CodeBadRequest:
			t.Fatalf("a volume with %s was refused with %s (%v), want %s", p, he.Code, err, helperapi.CodeBadRequest)
		case p == "" && he.Code != helperapi.CodeVolumeBad:
			t.Fatalf("a well-formed volume on a non-image got %s (%v), want %s before any lock or device", he.Code, err, helperapi.CodeVolumeBad)
		}
		if len(v.busy) != 0 || len(v.epochs) != 0 {
			t.Fatalf("a refused attach changed the fence table: busy %v epochs %v", v.busy, v.epochs)
		}
	})
}
