Last update: 2026-12-11 21:50 PT. e2e-container ForkBombContained timeout: container pids.max now sized to memory.

## Finding

`make e2e-container` (release.yml mac-firecracker) failed TestE2EContainer:
the fork-bombed `lim` container's own exec
(`timeout 8 sh -c 'f() { f | f & }; f; sleep 10'`) didn't return within
the fixture client's 120 s timeout. The subtest's neighbour check passed.

- Not a code regression in the exec path: nothing in guestd's container
  code, hostd/vm, the guest kernel config or the e2e fixture's exec route
  changed between the last good run (e9fb2470) and 47c8c2dc, and both runs
  boot the same cached `debian-trixie-python` image (sha256:e7130f8e…).
  The `lim` container never uses the cloudflare-sandbox alias (#783).
- The subtest's time was already drifting: 11.5 s at 33e4d923, 44 s at
  e9fb2470 (same code), 125 s (timeout) at 47c8c2dc.
- Cause: a `{vcpu: 0.25, memoryMib: 256}` container got pids.max 4096
  (hostd/containers.go). The guest has no memory cgroup, and 4096 dash
  processes don't fit in 256 MiB, so the bomb fills guest RAM before it
  hits pids.max. Then the guest thrashes, or runs out of memory and the VM
  dies, and how long the bomb's own `timeout` takes is luck.

Measured in Lima twd-dev with the 47c8c2dc vm-assets, the same container
shape and argv (a throwaway test against `hostd/vm`'s BootContainer):

| pids.max | result |
| --- | --- |
| 4096 | exit 124 after 103 s (load avg 1286); another run: exec stream EOF at 20 s, container gone |
| 2048 | exit 137 at 25 s then container gone; another run 8.0 s |
| 1024 | exit 124 in 8.7 s, 8.1 s |
| 512 | exit 124 in 8.1 s |

## Fix

`sandbox.ContainerPids(memMiB)`: 4 per MiB, at most 4096 (lite 1024,
basic and up 4096). docs/containers.md says so.

## Tests

See the PR body.
