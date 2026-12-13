package vm

// Fuzz harness for KernelArch, which reads the header of an operator-
// supplied guest kernel before Firecracker boots it. The oracle is the
// header layout it documents, applied by hand: a 64-byte header; an ELF
// file (\x7fELF) names its machine at offset 18, in the byte order
// e_ident[EI_DATA] gives (62 = x86-64, 183 = AArch64); an arm64 Linux Image
// has "ARM\x64" at offset 56. Anything else, or a shorter file, is an
// error; the result is one of the two architectures or an error, never
// both, and CheckArch accepts the kernel on its own architecture only.

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func headerArch(b []byte) string {
	if len(b) < 64 {
		return ""
	}
	if string(b[:4]) == "\x7fELF" {
		var m uint16
		if b[5] == 2 {
			m = uint16(b[18])<<8 | uint16(b[19])
		} else {
			m = uint16(b[19])<<8 | uint16(b[18])
		}
		switch m {
		case 62:
			return "amd64"
		case 183:
			return "arm64"
		}
		return ""
	}
	if string(b[56:60]) == "ARM\x64" {
		return "arm64"
	}
	return ""
}

func FuzzKernelArch(f *testing.F) {
	f.Add(fakeELF(62))
	f.Add(fakeELF(183))
	f.Add(fakeELF(243))
	be := fakeELF(0)
	be[5] = 2
	binary.BigEndian.PutUint16(be[18:], 183)
	f.Add(be)
	f.Add(fakeImage())
	f.Add([]byte("\x7fELF"))
	f.Add([]byte{})
	f.Add(append([]byte("MZ"), make([]byte, 100)...))
	short := make([]byte, 63)
	copy(short, "\x7fELF")
	f.Add(short)
	both := fakeELF(62)
	copy(both[56:], "ARM\x64") // ELF wins: the Image magic is checked second
	f.Add(both)
	f.Fuzz(func(t *testing.T, b []byte) {
		dir := t.TempDir()
		kernel := filepath.Join(dir, "vmlinux")
		if err := os.WriteFile(kernel, b, 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := KernelArch(kernel)
		if (got == "") == (err == nil) {
			t.Fatalf("KernelArch = %q, %v: want exactly one of an architecture and an error", got, err)
		}
		if got != "" && got != "amd64" && got != "arm64" {
			t.Fatalf("KernelArch = %q: not an architecture tailworks knows", got)
		}
		if want := headerArch(b); got != want {
			t.Fatalf("KernelArch = %q, %v; the header says %q", got, err, want)
		}
		if again, _ := KernelArch(kernel); again != got {
			t.Fatalf("KernelArch is not deterministic: %q then %q", got, again)
		}
		// No manifest next to the rootfs: CheckArch decides on the kernel alone.
		rootfs := filepath.Join(dir, "rootfs.ext4")
		if err := os.WriteFile(rootfs, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		for _, host := range []string{"amd64", "arm64"} {
			if cerr := CheckArch(kernel, rootfs, host); (cerr == nil) != (got == host) {
				t.Fatalf("CheckArch(%q host) = %v for a %q kernel", host, cerr, got)
			}
		}
	})
}
