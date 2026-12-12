---
kind: breaking
upgrade: [config-default]
---
`tw-hostd` and `tw-mgmt` now run with the timing `tw up` has always used,
so hosts added with `tw host add` and mgmt replicas run the tested values:
the host heartbeat is 1 s (was 3 s), a killed node answers object_killed
for 12 s (was 10 s), and `tw-mgmt` deletes a killed object's device 8 s
after the kill (was at once). A kill through a `tw-mgmt` you run yourself
now returns the devices still to be deleted in `devicesDeleting`, and each
host sends three times as many heartbeats (well within the default
per-host API limit). `tw up` is unchanged.

Removed daemon flags that nothing set: `tw-hostd -vm-kernel`, `-vm-rootfs`,
`-vm-helper`, `-firecracker`, `-jailer`, `-vz-vmm`,
`-vm-container-kernel`, `-container-image-cache` and `-install-prefix`,
and `tw-mgmt -version`. For one release they are still accepted, hidden
from `-help` and ignored with a warning; `tw up` no longer passes
`-version`. The microVM paths take their defaults (the release's guest
assets, the tw-vmhelper socket, `/usr/local/bin/firecracker` and `jailer`),
or the environment variables `TW_VM_KERNEL`, `TW_VM_ROOTFS`,
`TW_VM_HELPER`, `TW_VM_CONTAINER_KERNEL`, `TW_VZ_VMM`, `TW_VM_FIRECRACKER`
and `TW_VM_JAILER` in `tw-hostd`'s environment. `-self-upgrade` upgrades
the install.sh prefix `tw-hostd` runs from.

`tw-hostd -help` and `tw-mgmt -help` list their flags in sections
(Identity and topology, Timing, Security, …, Development and test). A
missing control URL now names the value to pass.

Operator action: remove the flags above from service units before the
next release. To keep the old timing, pass `tw-hostd -heartbeat 3s
-kill-tombstone 10s` and `tw-mgmt -device-delete-delay 0`.
