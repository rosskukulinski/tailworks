---
kind: security
upgrade: []
---
The shared-host socket scan behind `tw doctor`'s `host_sockets` row, `tw
tenant add` and tw-hostd's refusal of a second tenant now accounts for the
root microVM helper's socket, `/run/tailworks/vmhelper.sock`, the way it
does the system tailscaled's. `tw doctor` names it with its mode: info
while every workload is denied AF_UNIX, a warning when the host has no
Landlock sandbox or a Node app listens on a unix socket. In those two
cases a host set up for the microVM tier serves one tenant's process-tier
workloads only, unless started with `tw up --insecure-shared-host`. The
helper already refuses a sandboxed peer whatever its uid; this is the
detection half.
