---
kind: security
upgrade: []
---
The microVM tier's root helper (`tw-vmhelper`) now refuses a connection
from a sandboxed workload process, whatever uid it runs as, and decides
whether a peer may use it before it reads a request from it. Before, the
helper authorized a connection by peer uid alone, after reading the first
request; process-tier workloads run as the tailworks user, so a workload
process that could open a unix socket was authorized as if it were
tw-hostd. What it could then do was bounded by the helper's per-request
checks: the microVM tier's availability on that host and tw-hostd's warm
base snapshots, not another tenant's VM, volume or key. A refused `tw
doctor` or `tw host setup` now reads the helper's reason instead of a
connection reset.

Operator action: on a Linux host set up for the microVM tier, run `sudo
~/.tailworks/bin/tw host setup --microvm` again after upgrading. `tw
upgrade` does not replace the root-owned helper, and the helper protocol is
unchanged, so `tw doctor` does not ask for it.
