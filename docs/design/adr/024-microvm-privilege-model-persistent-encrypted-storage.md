# ADR-024: microVM privilege model and persistent encrypted storage

**Date:** 2026-11-08
**Status:** Accepted (implemented, tailworks L3).
**Context (added 2026-12-12):** Firecracker needs KVM and a jailer that runs
as root (chroot, cgroups, seccomp), while tailworks runs as an ordinary user
(ADR-023). Durable Object storage of a microVM workload lives on a host
volume that another tenant's workload, or the host user's other processes,
must not be able to read.
**Decision:** A one-time `sudo tw host setup --microvm` installs `tw-vmhelper`, a root systemd service with a fixed capability set that authorizes callers by uid, receives open fds rather than paths, and runs Firecracker through the **jailer** (chroot, own uid/gid, cgroup v2 CPU/memory, seccomp). After setup, tailworks runs as the user. DO storage lives on a per-(tenant, workload) host volume encrypted with **dm-crypt**, keyed from custody and released only to the lease holder at the current epoch; a volume can never attach to two VMs. Measured: boot→ready ~0.7 s, 160–190 MiB/VM, storage survives VMM SIGKILL, redeploy, clean reboot and power cut.
**Open:** snapshot restore; amd64 microVM assets; the 12–17 s client re-find delay after host reboot (under diagnosis).
**Consequences (added 2026-12-12, from the 2026-12 ADR review):** The
privilege model held through two helper hardening rounds
(`security/LEDGER.md` H11, H16; [#149](https://github.com/rosskukulinski/tailworks/issues/149), [#151](https://github.com/rosskukulinski/tailworks/issues/151)): the helper takes
fds, not paths, and authorizes callers by uid. The per-workload volume key
released at the lease epoch is the only data key tailworks has
([ADR-064](064-custody-default.md)); the microVM tier is opt-in per workload
([ADR-067](067-isolation-unit.md)), and `tw host setup --microvm` is the one
root step ([footprint.md](../../footprint.md)).
