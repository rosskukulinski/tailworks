//go:build pysnapbench && linux

package vm

import (
	"os"
	"testing"
)

func pySnapBackend(t *testing.T) *Backend {
	b, err := New(Config{Kernel: os.Getenv("TW_VM_KERNEL"), Rootfs: os.Getenv("TW_VM_ROOTFS"), HugePages: os.Getenv("TW_VM_HUGEPAGES"), Helper: os.Getenv("TW_VM_HELPER")})
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}
