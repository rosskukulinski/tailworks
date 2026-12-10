package main

import "github.com/rosskukulinski/tailworks/internal/hostdrun"

// hostdVMEnv applies the microVM asset overrides from the environment
// (#489; they replace the removed -vm-kernel, -vm-rootfs, … flags). They
// are the names the Makefile and the VM tests already use. Only the
// tw-hostd binary reads them: `tw up`'s embedded host ignores its caller's
// environment, and workerd gets hostd.WorkerdEnv, never hostd's own.
func hostdVMEnv(v hostdrun.VMOptions, getenv func(string) string) hostdrun.VMOptions {
	for _, e := range []struct {
		name string
		to   *string
	}{
		{"TW_VM_CONTAINER_KERNEL", &v.ContainerKernel},
		{"TW_VM_FIRECRACKER", &v.Firecracker},
		{"TW_VM_HELPER", &v.Helper},
		{"TW_VM_JAILER", &v.Jailer},
		{"TW_VM_KERNEL", &v.Kernel},
		{"TW_VM_ROOTFS", &v.Rootfs},
		{"TW_VZ_VMM", &v.VzVMM},
	} {
		if s := getenv(e.name); s != "" {
			*e.to = s
		}
	}
	return v
}
