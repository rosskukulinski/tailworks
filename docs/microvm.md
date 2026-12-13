# The microVM tier

The microVM tier runs each workload in its own virtual machine instead of a
host process: Firecracker with KVM on Linux, Apple's Virtualization.framework
on an Apple-silicon Mac. It is also what runs containers
([containers.md](containers.md)). Pick it per app with `"tier": "microvm"`
in `tailworks.jsonc` ([tailworks-jsonc.md](tailworks-jsonc.md)); how it
compares with the process tier is in
[security-model.md](security-model.md#isolation-tiers).

Install tailworks first ([INSTALL.md](INSTALL.md)). Then:

- **Linux:** a one-time `sudo tw host setup --microvm`
  ([Linux](#linux-firecracker-kvm)).
- **macOS:** no setup and no sudo; tw-hostd turns the tier on by itself
  when it finds the guest ([macOS](#macos-virtualizationframework)).

## Linux (Firecracker, KVM)

On Linux with KVM, tailworks can run each workload in its own **Firecracker
microVM** instead of a host process. Every tailnet identity (node keys,
auth keys) stays in tw-hostd on the host; the guest gets only plaintext
DO storage and workerd. A linux-arm64 or linux-amd64 release **built with
the microVM assets** ships everything the tier needs in
`~/.tailworks/share/tailworks/vm/`, for its arch: the guest kernel (`vmlinux`, Linux
6.1 LTS with Firecracker's CI config plus erofs/overlayfs; `kernel.json` has
its hashes), the read-only guest image (`rootfs.ext4`, reproducible;
`manifest.json` has its hashes and arch), Firecracker and its jailer
(v1.17), plus `bin/tw-vmhelper`. Every input is pinned in
`guest/inputs.sh`; `make vm-assets GUEST_ARCH=amd64|arm64` builds either
arch on either. A guest of the wrong arch is refused (`tw doctor`:
`microvm_tier warn … is arm64, this host is amd64`).

An npm install gets the same files from the opt-in guest package
`@tailworks/vm-linux-arm64` or `@tailworks/vm-linux-amd64`
([Install with npm](INSTALL.md#install-with-npm)); run the setup below with the
platform package's own `bin/tw` instead of `~/.tailworks/bin/tw` (`tw
doctor`'s `microvm_tier` row prints the full command).

> **Check your tarball.** The guest image can only be built on Linux.
> `make release` includes it when it runs on Linux or when Lima `tw-dev`
> is running on the Mac (`scripts/vm-assets-lima.sh` builds it there and
> caches it); otherwise it prints a warning and the tarball has **no
> microVM tier**: `share/tailworks/release.json` says `"microvm": false`,
> `share/tailworks/vm/` is absent, and `tw doctor` reports `firecracker: skip …
> install a linux release built with the microVM assets`. The process tier
> (Landlock + seccomp) is unaffected. The GitHub release workflow builds every guest
> on Linux runners and refuses to publish a tarball without one
> (`RELEASE_VM_ASSETS=1`), so a GitHub release always has the tier;
> `release.json` says `"microvm": true`.

### What you need

- Linux arm64 or amd64 (x86_64) with `/dev/kvm` (bare metal, or a VM with
  nested virtualization), cgroups v2 and systemd. Tested end to end on
  Ubuntu 24.04 arm64. On amd64, `make e2e-vm` passes on a nested KVM test
  host (2026-11-22); containers on amd64 are not verified yet
  ([details](install-testing.md#the-microvm-tier)).
- For `cloudflare/sandbox` containers on arm64: nothing to do. mgmt fetches
  tailworks' published arm64 rebuilds (pinned by digest) on first use; with
  `tw-mgmt -no-mirror`, build them with Docker and `tw image push` them
  ([containers.md](containers.md#platforms)).
- `cryptsetup`, `losetup`, `mkfs.ext4`, `ip` (Ubuntu/Debian cloud images
  have them; else `apt-get install cryptsetup-bin util-linux e2fsprogs iproute2`).
- For tenants that don't trust each other, a host set up as Firecracker's
  [production host setup](https://github.com/firecracker-microvm/firecracker/blob/main/docs/prod-host-setup.md)
  describes: the kernel's side-channel **mitigations on** (no
  `mitigations=off`; nothing `Vulnerable` in
  `/sys/devices/system/cpu/vulnerabilities/`, current microcode), **SMT
  off** (`nosmt`), and **KSM off** (`/sys/kernel/mm/ksm/run` = 0). A guest
  runs native code, so these are what separates its tenant from the
  others on the same cores. `tw doctor` reports them (`side_channels`);
  see [security-model.md](security-model.md#side-channels).

### One-time setup (the only sudo)

```sh
./install.sh                                   # as you, into ~/.tailworks (no sudo)
sudo ~/.tailworks/bin/tw host setup --microvm       # sudo's PATH lacks ~/.tailworks/bin: use the full path
tw doctor                                     # "microvm_tier: ok"
```

`tw host setup --microvm` (for `$SUDO_USER`, or `--user <name>`):

- installs **root-owned copies** of `tw-vmhelper`, `firecracker` and `jailer`
  in `/usr/local/libexec/tailworks` (root never runs code from your writable `~/.tailworks`);
- writes `/etc/tailworks/vmhelper.json` (which uids may use the helper) and
  `/etc/tailworks/setup.json` (what to undo);
- installs and starts **`tw-vmhelper.service`** (systemd, enabled at boot):
  root, with a bounded capability set (`CAP_NET_ADMIN CAP_SYS_ADMIN
  CAP_SYS_CHROOT CAP_SETUID CAP_SETGID CAP_CHOWN CAP_FOWNER CAP_DAC_OVERRIDE
  CAP_DAC_READ_SEARCH CAP_MKNOD CAP_KILL CAP_SYS_RESOURCE CAP_IPC_LOCK`),
  `NoNewPrivileges`, and `Delegate=yes` for the per-VM cgroups. It listens on
  `/run/tailworks/vmhelper.sock`, authorizes every connection by its peer uid
  before reading anything from it, and refuses a sandboxed workload process
  whatever its uid (process-tier workloads run as your user too). The marks
  it looks for are `no_new_privs` plus a seccomp filter; the unit `tw up
  --service` writes for tw-hostd sets neither, and a drop-in that adds both
  makes the helper refuse tw-hostd as well. It serves at most `maxConns`
  connections at once (`vmhelper.json`; default `maxVMs` + 64: one per VM,
  one per base snapshot, and `tw doctor`'s pings), drops a connection that
  sends nothing for ten seconds, and answers a uid it refuses at most eight
  at a time;
- adds you to the `kvm` group (tailworks itself doesn't depend on it);
- reserves 2 MiB **huge pages** for guest RAM (`/etc/sysctl.d/60-tw-microvm.conf`;
  default enough for 4 VMs, at most ¼ of RAM; `--hugepages N`). Under nested
  virtualization they cut workerd start-up from ~3.7 s to ~0.5 s.

After that **tailworks runs as you**: `tw up …` as usual. `tw up` prints
`tiers: process [Landlock+seccomp, landlock (ABI 4)], microvm [Firecracker,
jailed, via tw-vmhelper; "tier": "microvm" in tailworks.jsonc]`. Without the
setup the host offers the process tier only: mgmt places `"tier": "microvm"` on a host that offers it (`503 no_host` if none), and a host that cannot run it refuses it (`tier_unavailable`), never running it in the process tier;
and `tw doctor` says why (`microvm_tier: warn … fix: sudo
~/.tailworks/bin/tw host setup --microvm`).

### Deploying in a microVM

Add `"tier": "microvm"` to the app's `tailworks.jsonc`, then `tw deploy`.
`tw status --json` shows the VM (pid, boot times, jail, volume). Each VM:

- runs through the **jailer**: its own chroot (`/var/lib/tailworks-vm/jail/…`),
  its own uid/gid, its own network namespace, cgroup v2 `cpu.max` (vCPUs)
  and `memory.max`, and Firecracker's default seccomp filters;
- has a **persistent, encrypted DO volume** per (tenant, workload):
  `~/.tailworks/hostd/tenants/<t>/workloads/<w>/do.img`, a LUKS2 image opened with
  dm-crypt **on the host**. Its key is created in tw-mgmt's custody and
  released only to the host that holds the workload's lease, at that epoch.
  The guest sees plaintext ext4 on `/dev/vdc`; the key never enters it.
  DO SQLite and KV survive a VM crash (SIGKILL), a redeploy, and a host
  reboot or power cut (the helper starts at boot; run `tw up` again, and
  objects rejoin with the same nodes);
- is attached to its volume **alone**: a redeploy stops the old VM (which
  unmounts and releases the volume) before the new one starts, and the
  helper refuses a second attach (`volume_busy`) or an older epoch
  (`volume_fenced`);
- runs **workerd as an unprivileged user** inside the guest (`workerd`, uid
  1000). tw-guestd, the guest's PID 1, is root: it alone reads the config
  drive (root-only once read), holds the control-channel token and mounts
  the DO volume, which it hands to that user. After a V8 escape, tenant code
  is an ordinary user in its own VM, not the VM's root; the VM is still what
  separates it from the host and from other tenants. The first start of a
  workload after an upgrade to this hands the files on its volume to that
  user, once.

**Fast starts.** tailworks keeps a small **warm pool** of pre-booted VMs that hold
no tenant code (auto: 2 within the huge-page reservation; on a host you add
with `tw host add`, `tw-hostd -vm-pool -1` turns it off). A deploy or
restart claims one and loads the workload into it, and the VM is never
reused for another workload. When the pool is empty, a VM is **restored from a base snapshot** of a warm VM that
holds no tenant code and no keys (`-vm-snapshot`, on by default) instead of
booting one. Use `-vm-snapshot-refill` to refill the pool by restoring too:
refills are faster, but claims are slower. Each restored VM gets private
copies of its memory pages; no page is shared between VMs. The base is
rebuilt at every start and every hour (`-vm-snapshot-rotate`). The numbers
are in [install-testing.md](install-testing.md#the-microvm-tier).

Check a running VM: `tw host vmcheck <workload> [--keyscan]` (guest memory,
DO volume fsync latency, and a scan of the guest's disks, files and full RAM
for any node key, `tskey-` or the volume key).

### Removing it

```sh
tw down
sudo ~/.tailworks/bin/tw host setup --undo
```

This stops the service (and every microVM), and removes the unit,
`/usr/local/libexec/tailworks`, `/etc/tailworks`, `/var/lib/tailworks-vm`, the sysctl file
(huge pages back to their old value) and the `kvm` membership it added. Your
DO volumes stay in `~/.tailworks` until `tw uninstall`.

## macOS (Virtualization.framework)

On an Apple-silicon Mac, tailworks can run each workload in its own
**microVM on Apple's Virtualization.framework** instead of a host process,
and run containers (`ctx.container`, the Sandbox SDK;
[containers.md](containers.md)). Unlike Linux there is **no setup and no
sudo**: each VM is one `tw-vz` process that runs as you. tw-hostd turns the
tier on by itself when it starts and finds everything it needs.

### What you need

- macOS 14 or later on Apple silicon.
- **The microVM guest**, the guest kernel and image (below). The release
  tarball has it. An npm install doesn't, until you add the guest package
  for your version: `npm install -g @tailworks/vm-darwin-arm64@<version>`
  ([Install with npm](INSTALL.md#install-with-npm)).
- **`bin/tw-vz`**, the VMM that runs each guest. It is in the release
  tarball and in the npm platform package, signed with Apple's
  virtualization entitlement (`com.apple.security.virtualization`). macOS
  refuses to start a VM from a binary without it. Check it with
  `codesign -d --entitlements - ~/.tailworks/bin/tw-vz`.
- **For containers:** `mkfs.erofs` (`brew install erofs-utils`); tw-hostd
  converts each image to erofs with it. tw-hostd finds it on its PATH or in
  `/opt/homebrew/bin`, so it works under `tw up --service` too (the
  LaunchAgent's PATH is tw's bin, `/usr/local/bin`, `/usr/bin` and `/bin`).

### The guest

`share/tailworks/vm/` in the release (`~/.tailworks/share/tailworks/vm/`)
holds the guest kernel (`vmlinux`, Linux 6.1 LTS with virtiofs and
erofs/overlayfs; `kernel-manifest.json` has its hashes), the read-only guest
image (`rootfs.ext4`, the same image the Linux tier boots; `manifest.json`
has its hashes and arch), and the source offers (`KERNEL-SOURCE.md`,
`ROOTFS-SOURCE.md`). tw-hostd looks for the guest next to the release
first, then in the npm guest package `@tailworks/vm-darwin-arm64` (only at
tw's own version), then in `~/.tailworks/vm/`. A guest of another arch is
refused. Inside the guest, workerd runs as an unprivileged user, as on
Linux ([Deploying in a microVM](#deploying-in-a-microvm)).

### Turn it on and check it

tw-hostd picks its tiers **when it starts**. After you install the guest,
`tw-vz` or erofs-utils, restart it:

```sh
tw down && tw up
```

Then check, in this order:

- `tw up`'s host line: `tiers: process [Seatbelt, …], microvm
  [Virtualization.framework, …], containers` when both are on;
  `…; containers off: see tw doctor` when the microVM tier is on but
  containers aren't; `tier: process [Seatbelt, …; microVM tier off: see
  tw doctor]` when the tier is off.
- `tw host ls --json`: the host's `tiers` lists `microvm` and `containers`.
- `tw doctor`: `microvm_tier` says what is missing and the one fix: an npm
  install without the guest package (or with another version of it), no
  guest in `share/tailworks/vm`, no `tw-vz`, a `tw-vz` that can't configure
  a VM (unsigned, or without the entitlement), or a tw-hostd that started
  without the tier (`tw down && tw up`). `containers` says `ok`, or why
  not (the same microVM reason, or `mkfs.erofs` missing).

Then deploy with `"tier": "microvm"` in the app's `tailworks.jsonc`, or an
app with a `containers` entry. Without the tier, mgmt doesn't place such an
app on this host (`503 no_host` if no host offers it), and a host never runs
it in the process tier instead (`tier_unavailable`).

### Rosetta

The `cloudflare/sandbox` images are linux/amd64. `tw-hostd -vm-rosetta`
shares Rosetta for Linux into each guest, so a host started with it runs
amd64 images from its local image directory (`-container-image-dir`) as
they are ([containers.md](containers.md#platforms)). `tw up` has no way to
pass the flag to its own host: it is for a host you add with `tw host add`
and run with `tw-hostd -vm-rosetta`. Images that mgmt pins at deploy follow
the host's registered arch (arm64) either way, so through mgmt's registry
a Mac runs tailworks' arm64 rebuilds. Rosetta for Linux must be installed
(`softwareupdate --install-rosetta`); `tw doctor`'s `microvm_tier` row says
whether it is.

### Limits

- **No guest RAM scan.** `tw host vmcheck <workload> --keyscan` scans the
  guest's disks and files for keys, but not its memory:
  Virtualization.framework won't save a running guest's state here.
- **Development grade for tenants that don't trust each other.** macOS
  doesn't expose the CPU's side-channel posture (kernel mitigations, SMT),
  so `tw doctor`'s `side_channels` row can't check it. Run tenants that
  don't trust each other on a Linux host with its mitigations on
  ([Linux](#linux-firecracker-kvm),
  [security-model.md](security-model.md#side-channels)).
- The warm pool and base snapshots (`-vm-pool`, `-vm-snapshot`) are
  Firecracker only: every vz guest cold-boots.
