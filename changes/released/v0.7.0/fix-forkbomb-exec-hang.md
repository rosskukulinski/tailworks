---
kind: fix
upgrade: [config-default]
---
A container's process limit (`pids.max`) now scales with its memory: 4 per
MiB, at most 4096. Containers of 1 GiB or more keep 4096; a `lite` (256 MiB)
container now gets 1024 instead of 4096. With 4096, a fork bomb in a small
container ran its guest out of memory before it reached the limit, so the
runaway exec could hang until the caller's timeout, or the container died.
Now `timeout` and similar ends such an exec on time. Neighbours were never
affected.
