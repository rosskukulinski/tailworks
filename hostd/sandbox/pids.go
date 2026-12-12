package sandbox

// MaxContainerPids is pids.max for a container with memory to spare.
const MaxContainerPids = 4096

// ContainerPids is pids.max for a container VM with memMiB of guest RAM:
// 4 per MiB, at most MaxContainerPids. The guest has no memory cgroup, so
// pids.max is what stops a fork bomb, and it has to stop it before the
// bomb's tasks (each a kernel stack, page tables and a few dirty pages)
// fill guest RAM. Measured on Firecracker (arm64, 256 MiB guest, 1/4 vCPU)
// with `timeout 8 sh -c 'f() { f | f & }; f'`: at 4096 the guest thrashed
// for 100 s or more, or ran out of memory and died, before the bomb's own
// timeout could end it; at 2048 it still ran out of memory at times; at
// 1024 (and 512) the bomb hits pids.max and timeout ends it in 8 s.
func ContainerPids(memMiB int) int {
	return min(max(memMiB*4, 64), MaxContainerPids)
}
