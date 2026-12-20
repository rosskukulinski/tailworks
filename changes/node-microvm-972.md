---
kind: breaking
upgrade: [protocol, workerd]
---
Node.js apps (`"runtime": "node"`) now run in the microVM tier (issue
#972). With `"tier": "microvm"` in `tailworks.jsonc`, or a tenant whose
tier is microvm, the app runs in its own Firecracker VM (Linux with KVM) or
Virtualization.framework VM (macOS) on Node 24 LTS, which the guest image
now ships (the official nodejs.org build, pinned by sha256 in
`guest/inputs.sh`; the image grows by about 120 MB). The caller key and the
egress proxy stay on the host: hostd signs `x-tw-caller` before the request
enters the VM, and the app's `HTTP_PROXY` is hostd's proxy on the VM's
gateway, which resets every other connection, so a Node app in a microVM
reports `egress enforced` on every host. Its V8 heap is capped at 60% of
the guest's RAM (`-vm-mem-mib`, default 512 MiB), and `TW_DATA_DIR` is the
workload's encrypted volume. `node.listen: "unix"` and secrets are refused
in the tier. See `docs/node-tier.md` "In a microVM"; ADR-062 is amended.

Operator action: on a tenant whose tier is microvm (`tw tenant set
<tenant> --tier microvm`), Node apps used to run in the process tier
anyway; after the upgrade they run in microVMs when they next start. A
host without the microVM tier then refuses them (`tier_unavailable`), and
a Node app with secrets is refused (`secrets_unsupported_tier`): set
`"tier": "process"` in such an app's `tailworks.jsonc` to keep it where it
was. Upgrade the guest image with hostd (they ship together): an older
guest image has no Node.js, and hostd says so instead of booting it.
