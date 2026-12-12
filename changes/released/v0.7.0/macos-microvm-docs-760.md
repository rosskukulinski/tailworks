---
kind: feature
upgrade: []
---
`tw doctor` on macOS has a `microvm_tier` row, like Linux: it names why the
microVM tier is off (an npm install without its guest package, no guest in
`share/tailworks/vm`, no `tw-vz` or one that can't configure a VM, or a
tw-hostd that started without the tier) and the one fix. The `containers`
row now gives that reason instead of only "the microVM tier is off", on
macOS and Linux. tw-hostd finds `mkfs.erofs` in `/opt/homebrew/bin` when it
isn't on PATH, so containers work under `tw up --service` on Apple silicon
with Homebrew's erofs-utils. docs/INSTALL.md has a section on the macOS
microVM tier, and docs/containers.md now says what `ctx.container.start()`
does on a host without containers: it returns, and `monitor()` and `exec()`
reject with `tier_unavailable`.
