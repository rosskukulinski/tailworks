# Multi-process security audit (ws-processes), 2026-12

Master `ae6ab507` (release line 0.7.0). Read-only code review of every
process boundary and IPC channel of tailworks: tw ↔ tw-mgmt, tw-mgmt ↔
tw-hostd, tw-hostd ↔ workerd/node, tw-hostd ↔ netd, tw-hostd ↔ tw-vmhelper
(root), tw-vmhelper ↔ Firecracker/jailer, host ↔ guest (tw-guestd), the
macOS tw-vz backend, containers, and filesystem/process lifecycle.
Request-level authz of mgmt's `/v1` API and of netd's ingress belong to the
sibling workstreams (security-mgmt, security-dataplane) and are not
re-derived here.

Method: code review only. Hermetic unit tests were run where the package
builds and needs no VM/root (`go vet` cross-compiled for linux/amd64 on the
four Linux-only packages; `go test` on `internal/procsb`, `hostd/vm/helperapi`,
`internal/shutconn`, `internal/inproc`). No live VMs, no Firecracker, no
root, no Lima. A claim that only a Linux root host with the helper installed
could execute is marked PLAUSIBLE per `security/LOOP.md` hard rule 6;
CONFIRMED means a re-read `file:line` trace or an executed test. The north
star is invariant I8: a privileged helper validates every field of every
message from a less-trusted party and fails one session, never the process.

Severity scale (RED-TEAM.md Pass 1): Critical = cross-tenant / full platform
compromise; High = cross-trust-boundary within a tenant or defeat of a
headline control; Medium/Low as noted. Boundaries B1–B11 are THREAT-MODEL.md
§2.

**Disclosure gate.** One CONFIRMED finding (severity **High**, boundary
**B1**) was withheld from this file until its fix merged: PR-01 below,
ledger row `H-vmhelper-tenant-reach`, fixed in #958. Everything else was
public from the start.

---

## 1. Process and privilege map

| Process | Runs as | Trust | Spawns | Talks to (how) |
|---|---|---|---|---|
| `tw` (CLI) | operator | operator | `tw-hostd`, `tw-mgmt`, supervisor (`cmd/tw/up.go:811`, `Setsid`) | mgmt over tsnet SOCKS5 loopback (`loopback.json`, 0600) or mgmt unix socket + per-host token (`-local-dev`) |
| `tw-mgmt` | tailworks user | platform root of trust (mints, custody, audit key) | — | hosts via tsnet push / unix socket; serves `/v1` |
| `tw-hostd` | tailworks user (**= workload uid on the process tier**) | platform on the host | workerd/node children; microVM via helper; embeds netd | mgmt client (unix socket + `Tw-Host-Token`, or tsnet); push server (`hostd.sock` 0600 + `procsb.Guard`; tsnet push with `pushAuth`); vmhelper (SEQPACKET socket) |
| `tw-vmhelper` | **root** (systemd, bounded caps) | most privileged on the host | jailer → Firecracker | SEQPACKET unix socket `/run/tailworks/vmhelper.sock`, **0666**, authz by peer uid (`SO_PEERCRED`) against `AllowedUIDs` |
| jailer + Firecracker | jail uid `UIDBase+slot` (3.9e9+) | least-privileged infra | guest kernel | Firecracker API over `chroot/api.sock`; owns its chroot dir |
| `tw-guestd` | **root inside the guest**, PID 1 | guest supervisor | workerd / container init | vsock NDJSON control (`CtlToken`); exec streams (per-exec token) |
| guest workerd / container | **root inside the guest** (PR-04) / dropped caps + seccomp (container) | tenant code | — | its VM's gateway only |
| `tw-vz` (macOS) | tailworks user | host-side VMM launcher | Virtualization.framework XPC (own sandbox) | hostd via fds 3–6; guest via datagram NIC + vsock relay |

The one structural fact that drives the findings: **on the process tier a
workload runs under hostd's own uid** (THREAT-MODEL.md:172 "the same uid as
tailworks"). The OS sandbox (Landlock+seccomp / Seatbelt) is what separates
tenant code from the platform, not a uid boundary. Everything that the
sandbox does not deny, tenant code can do with hostd's authority.

## 2. IPC inventory (I8 verdict per channel)

| Channel | Transport | Authn | Validates every field? | Verdict |
|---|---|---|---|---|
| tw → mgmt (loopback) | tsnet SOCKS5 on 127.0.0.1 | per-start proxy cred (0600 file); WhoIs → operator | n/a (mgmt API) | OK |
| tw → mgmt (`-local-dev`) | unix socket 0600 in 0700 dir | `uidListener` (same uid) **and** `Tw-Host-Token` (const-time) **and** `procsb.Guard` (sandboxed peers refused) | n/a | OK — three independent gates (`mgmt/server.go:276`, `:333`) |
| mgmt → hostd (push) | tsnet | `pushAuth`: WhoIs must carry `tag:tw-mgmt`, pinned to mgmt's node ID | yes | OK |
| hostd push API | `hostd.sock` 0600 + `procsb.Guard(nil)` + shutconn | same uid, non-sandboxed | yes | OK |
| hostd → workerd (egress/obj/api) | Landlock: 3 loopback TCP + 32-byte `localToken` header; non-Landlock: unix sockets 0600 + `procsb.Guard(ownsPID)` | token (const-time) or pid descent | yes | OK |
| hostd → node | unix listener fd 3 or 127.0.0.1 fd; `NoListen` makes `listen()` a no-op | fd-passing | yes | OK |
| hostd ↔ netd | in-process (library) | n/a | n/a | OK |
| **hostd → vmhelper** | SEQPACKET socket | peer uid ∈ AllowedUIDs | yes (per-field, I8) | I8 strong; availability gap PR-02 |
| vmhelper → Firecracker | `chroot/api.sock` | filesystem (jail) | helper validates helper-side | OK, but PR-06 (path-follow) |
| host ↔ guest | vsock NDJSON, 1 MiB frames | `CtlToken` (const-time), per-exec stream token | mostly; PR-05 (unbounded stages map) | OK + PR-05 |
| tw-vz → hostd | fds 3–6 (NIC dgram, ctl, vsock, volume) | fd-passing | yes | OK |

Every privileged channel validates its inputs per field and fails the one
session on a bad message (`recoverConn` in the helper, `tokenEqual` that
never matches `""`, bounded frame readers). The I8 posture is strong. The
residual gaps are not validation: the helper lacks liveness/resource limits
on its socket (PR-02), and its authorization model is reviewed in the private
advisory.

## 3. Sandbox profile review vs docs/security-model.md

I checked the documented table (docs/security-model.md:118-128,
THREAT-MODEL.md:172) cell by cell against the code. It is accurate.

**Linux (`internal/procsb`).**
- Reads: `systemRO = /usr /lib /lib64 /lib32 /bin /sbin /etc /opt /nix/store
  /run/current-system` (`launch_linux.go:29`), `procRO`/`sysRO` global files
  (`:37-40`), own `/proc` entries, own dirs. Matches the doc. Landlock has no
  deny rules; the layout guard (`CheckLayout`, H-342) is what keeps state and
  credential files out of those trees. Confirmed present and wired into
  `tw up`, `tenant add|set`, `hostd.New`, `ensureTenant`, and `Profile.Apply`
  (LEDGER H-342-landlock-deny).
- seccomp denied list (`seccomp_linux_amd64.go`/`_arm64.go`): `ptrace`,
  `process_vm_readv/writev`, `kcmp`, `pidfd_getfd`, `mount` family,
  `pivot_root`, `chroot`, `bpf`, `perf_event_open`, `userfaultfd`, keyrings,
  `setns`/`unshare`, `kexec`, modules, `io_uring_*`, `clone3`, `seccomp`.
  `socket` restricted (AF_UNIX only when not `NoUnixSockets`; AF_INET/6
  SOCK_STREAM TCP only; AF_NETLINK ROUTE only); `kill`/`tgkill` self/group
  only; `listen` → 0 when `NoListen`. Matches the doc.
- `NoUnixSockets` is set unless `inst.ingressLn != nil || inst.snapshotRun ||
  (inst.node != nil && inst.node.listen != "unix")` (`seatbelt.go:237`). So a
  Node app in `listen:"unix"` mode keeps `socket(AF_UNIX)` — exactly as the
  doc's TCP/unix-socket cells already note (and as `sharedHostCheck` relies on
  for the tailscaled-socket case).

**macOS (`hostd/seatbelt_strict.go`).** `(allow default)`, then
`(deny file-read*)` + allow `/` literal + OS dirs/readonly/own;
`(deny file-write*)` + own + `/dev/null,zero,dtracehelper`;
`(deny network*)` + `tcp4 "localhost:<port>"` connect and bind lists;
`(deny signal)(allow signal (target same-sandbox))`;
`(deny process-exec*)` + runtime/prefix/own/OS subpaths; per-path
`(deny file-read* file-write* (subpath …))` for the deny list. Matches the
doc, including the documented caveat that the bind rule matches the port not
the address. `sbQuote` escapes `\` and `"`.

**Positive controls that hold** (recorded so a reader does not re-flag them):
`WorkerdEnv()` passes only `TZ` (#336, `workerdenv.go`); `procsb.Command`
sets `cmd.Env = []string{}`; `Sandboxed()` fails closed on an unknown pid;
`Guard` refuses sandboxed peers; instance dirs are unguessable
(`i<n>-<8 random bytes>`); `localToken` is a 32-byte random compared in
constant time; the live escape battery (`rt_sandbox_linux_test.go`, RT-08)
refuses read/write/TCP/UDP/AF_UNIX/ptrace outside the instance dir on ABI ≥ 4.

## 4. Root-helper review (`tw-vmhelper`)

The helper is well built for what it defends against (a compromised VMM) and
under-built for who can reach it.

**Strong:** euid-0 precondition and tool discovery at `New`
(`helper_linux.go` `New`); config must be root-owned and not g/w-writable
(`cmd/tw-vmhelper/main_linux.go:55`); `recoverConn` turns a panic into a
dropped connection, not a crashed helper (`helper_linux.go:284`, I8); every
`start` field is bounds-checked (`session_linux.go:17-45`: `ScratchMiB ∈
[0,1<<20]` only with Image, `MemMiB ∈ [128,32768]`, `VCPUs ∈ [1,32]`,
`MTU ∈ [576,9000]`, `Pids ≤ 1<<20`, `CPUQuotaUS` bounded, `VolumeSlot xor
Volume`, BootArgs no NUL/newline ≤1024, `net.ParseMAC`, `GuestCID ≥ 3`); the
LUKS key travels on stdin, never argv (`volume_linux.go:133`); volume images
must be owned by the caller uid and ≥64 MiB, locked `LOCK_EX|LOCK_NB`, and
fenced by `uid/UUID` epoch before and after `cryptsetup open`
(`volume_linux.go`); the uffd region table is validated (H11/#149,
`FuzzRegionTable`); only a `Base` session can become a snapshot base
(H16/#151, `baseguard_linux.go`).

**Weak — see findings:** the helper has no liveness/resource limits on its
socket and checks authz after a 1 MiB read (PR-02); `memdump` opens a
VMM-controlled path with symlink following (PR-06); `attach` publishes
`sess.vol` outside the session lock (PR-03). The jailer is **not** started
with `--new-pid-ns` (`session_linux.go:301`); defense-in-depth only, noted in
§6. The socket's authorization model (uid-based) is assessed in the private
advisory.

## 5. Host ↔ guest protocol review

- Config drive (`/dev/vdb`) is a plain tar parsed by `extractTar`
  (`guest/tw-guestd/main_linux.go:574`): names `filepath.Clean`ed, any name
  containing `..` skipped, symlink/hardlink entries ignored, 256 MiB
  per-file `LimitReader`, 0600/0700 modes, `guest.json` refused from a bundle.
  Sound.
- `CtlToken` is random per boot; pool/base copies share a pre-claim token
  that is replaced at claim by `Load.CtlToken` via `agent.rekey()`. Hello
  compares with `subtle.ConstantTimeCompare` and `""` never matches
  (`agent.go:118`). Exec streams carry a per-exec token, checked once in
  constant time.
- `load` verifies the bundle SHA-256, reseeds the guest CSPRNG
  (RNDADDENTROPY+RNDRESEEDCRNG), swaps the boot ID and token, then mounts the
  DO volume NOSUID|NODEV|NOEXEC. Debug-only ops (`probe`, `run`, `wbench`,
  `wkill`) are gated on `g.config().Debug`, which comes only from hostd
  config, never from a tenant (`main_linux.go:822+`). `ident` is also allowed
  while pooled. Sound.
- **PR-05:** `setGuestStages` merges guest-supplied map keys into
  `info.GuestStages` with no bound (`agent.go:270`), and `acceptCtl` spawns a
  goroutine per connection with no concurrent cap (`agent.go:123`). A hostile
  guest can grow hostd memory. Low.
- **PR-04:** the guest's own workerd is launched with no
  `SysProcAttr.Credential`, so it runs as **root inside the guest** in
  guestd's mount namespace (`main_linux.go:201`, `:1009`, `:1169`). After a
  V8 escape, tenant code can read `/dev/vdb` (the `CtlToken`) or ptrace PID 1.
  Container guests are unaffected (they pivot_root, drop caps, and seccomp
  AF_VSOCK). Bounded to the workload's own VM; no doc claims otherwise. Low.

## 6. Lifecycle review

- **Process groups / reaping:** workerd, node and the jailer all run with
  `Setpgid` so a sandboxed child can signal only its own group
  (`workload.go:999`, `node.go:257`, `session_linux.go:311`); `childreap.go`
  and `restart.go` kill the group; `WaitDelay` keeps a surviving child from
  hiding the exit. `devreap` guards `tw dev` dirs with a close-on-exec pipe to
  a `Setsid` watchdog (`devreap.go`). Sound.
- **fd inheritance:** every spawn passes only the intended `ExtraFiles` and
  closes them after `Start` (`workload.go:1001`, `node.go:265`,
  `nodelisten.go:159`, `vz_darwin.go:359`). `WorkerdEnv()`/node env are built
  explicitly, never inherited. Sound.
- **File modes:** secrets and state are 0600 in 0700 dirs throughout
  (`loopback.json`, `join.env`, host token, `hostd.sock`, instance sockets,
  volume images, snapshots, console/vmm logs). The `0o644`/`0o755` hits are
  all non-secret: service unit text, erofs images read through a jail bind
  mount, cgroup control files, generated scaffold under the operator's own
  dir. No world-writable or secret-leaking mode found **except the vmhelper
  socket** (0666; see PR-02).
- **systemd unit** (`host_setup_linux.go:51-66`): `NoNewPriviles=yes`,
  a bounded `CapabilityBoundingSet`, `RuntimeDirectory=tailworks`
  (`RuntimeDirectoryMode=0755`). Good hardening, but the helper itself then
  `chmod 0666`s the socket inside that dir.
- **Rlimits / core dumps:** `nofile_unix.go` raises RLIMIT_NOFILE for the
  children; no `RLIMIT_CORE=0` or `PR_SET_DUMPABLE=0` is set on the processes
  that hold key material (hostd holds volume keys in memory; the helper holds
  the LUKS key in its 1 MiB read buffers). A core dump of hostd or the helper
  would contain keys. Noted as hardening in the issues, not a standalone
  finding (local root could read the memory anyway).
- **Jailer PID namespace:** not enabled (`--new-pid-ns` absent,
  `session_linux.go:301`); container guests also have no CLONE_NEWPID
  (`container_linux.go`, defended by the ptrace cap-subset rule, documented
  in containers.md:229+). Defense-in-depth gap, not a finding.

## 7. Findings

Verification: an independent second reader re-traced every public finding on
2026-12-12 (`../AUDIT.md`, "Verification before filing"): PR-02…PR-05
CONFIRMED (PR-02 also reachable by the jail uid after a VMM escape, added
below); PR-06 CONFIRMED as PLAUSIBLE, on the production path
(`hostd/vmcheck.go:107`, `hostd/ctrcheck.go:178`).

Severity is Pass 1; boundary is THREAT-MODEL §2; "known?" is dedup against
LEDGER.md, RED-TEAM.md (RT-03, RT3-11, RT3-16, RT-08), THREAT-MODEL §2-3,
docs/security-model.md, docs/node-tier.md, docs/microvm.md, docs/containers.md,
and closed issues #121/#149/#151/#175/#335/#336/#342.

### PR-01 — tenant code could reach the root vmhelper (fixed in #958)
Severity High · Verdict CONFIRMED · Boundary B1. Withheld under the
disclosure gate until the fix merged. The root helper authorized a connection
by peer uid alone (`hostd/vm/helper/helper_linux.go`); process-tier workloads
run as hostd's uid, a Node app in `listen: "unix"` mode keeps `AF_UNIX`
(`hostd/seatbelt.go`), and Landlock below ABI 9 does not refuse the connect,
so such a workload was authorized as if it were hostd. The helper's per-field
validation (I8) bounded the damage to microVM-tier denial of service and the
destruction of hostd's warm base snapshots, which is why it is High, not
Critical. #958: `serveConn` refuses a peer that carries a sandbox's marks
(`procsb.Confined`) before the first read; `helperapi.Do` reads the refusal
instead of a reset. Ledger row `H-vmhelper-tenant-reach` (**fixed**);
detection half in #960; the remaining design question (passing the Node
unix listener as an fd so the app never holds `AF_UNIX`) is not filed yet.

### PR-02 — root vmhelper has no liveness or connection limits; authz runs after a 1 MiB read
- Severity: Medium · Verdict: CONFIRMED · Boundary: local uid → root helper (availability)
- Evidence: `cmd/tw-vmhelper/main_linux.go:73` — `os.Chmod(*sock, 0o666)`, world-connectable; `hostd/vm/helper/helper_linux.go:216-227` — `Serve` spawns `go serveConn` per accept with no concurrent/per-uid cap and no accept throttle; `helperapi/api.go:402-404` — `ReadRequest` allocates `make([]byte, 1<<20)` + oob **before** the read; `helper_linux.go:296` then `:308` reads the first request, and only `:312` checks `allowed(uid)`. An idle connection blocks in `ReadMsgUnix` holding ~1 MiB with no read deadline.
- Already known: no.
- Impact: any local user (the socket is 0666), and in the threat model the jail uid after a VMM escape, opens many connections and sends nothing; each parks a goroutine with a 1 MiB buffer in the **root** helper. No per-uid cap, no accept rate limit, no first-read deadline. The helper's memory grows until the cgroup/OOM killer reaps it, taking every microVM on the host with it.
- Fix: check `allowed(uid)` immediately after `peerUID`, before the first `ReadRequest`; set a read deadline on the first packet; cap concurrent connections per uid and in total; consider `SO_RCVBUF`/smaller initial buffer.

### PR-03 — `session.attach` publishes `sess.vol` outside the session lock, racing cleanup
- Severity: Low · Verdict: CONFIRMED · Boundary: vmhelper internal (availability)
- Evidence: `hostd/vm/helper/session_linux.go:584` — `sess.vol = a` is assigned with the comment "released in cleanup() from here on", but no lock is held and `cleanup()` (`:545`, `cleaned.Do`) reads `sess.vol` from the `wait()`/exit path. If the VMM exits while `attach` is between `vols.attach` (`:580`) and the assignment, `cleanup` can run first and miss the volume.
- Already known: no.
- Impact: a leaked dm-crypt mapping + loop device + flock; the volume stays `volume_busy` (rejecting the next lease holder) until the helper restarts. Not attacker-timed in the normal flow (attach precedes `load`), so Low.
- Fix: take the session mutex (shared with `cleanup`) around the `vols.attach`→`sess.vol=` sequence, and have `attach` release the volume itself if the session is already `cleaned`.

### PR-04 — guest workerd runs as root inside the guest
- Severity: Low · Verdict: CONFIRMED · Boundary: B1, confined to the workload's own VM
- Evidence: `guest/tw-guestd/main_linux.go:201`, `:1009`, `:1169` — workerd/warmup launched with `cmd.Env = {HOME,PATH,TZ}` and **no** `SysProcAttr.Credential`; guestd is PID 1 as root and does not drop privilege for workerd. Container init, by contrast, drops caps and pivots (`container_linux.go`).
- Already known: no (ADR-024 and the docs do not claim the guest workerd is unprivileged; the microVM boundary is the VM, not an in-guest uid).
- Impact: after a V8 escape inside a workerd microVM, tenant code is root in its own guest: it can read `/dev/vdb` (its `CtlToken`), ptrace guestd, and forge its own VM's control channel (fake `ready`, swallow `shutdown` → its own volume released unclean). No cross-tenant or host effect; the VM boundary holds. The `CtlToken` therefore protects container guests but adds nothing for workerd guests.
- Fix: run the guest workerd as a dedicated unprivileged uid and make `/dev/vdb` root-only after `readConfigDrive`, or document explicitly that the workerd guest confers in-guest root and the `CtlToken` is not a control against the guest's own tenant.

### PR-05 — hostd grows unbounded on guest-supplied stage keys / control connections
- Severity: Low · Verdict: CONFIRMED · Boundary: host ↔ guest (availability)
- Evidence: `hostd/vm/agent.go:270-280` — `setGuestStages` copies every key of a guest-supplied `map[string]float64` into `m.info.GuestStages` with no cap on count or key length; `agent.go:123-129` — `acceptCtl` starts `go m.route(c)` per connection with no concurrent cap (each uses a 64 KiB reader for ≤30 s).
- Already known: no.
- Impact: a compromised guest sends boot/ready/pooled messages carrying large `Stages` maps, growing hostd's per-machine `info`. Bounded by the guest's own VM but it is hostd (platform) memory. Low.
- Fix: accept only known stage names (or cap to ≤64 keys and bound key length); cap concurrent control connections per machine.

### PR-06 — vmhelper `memdump` follows a VMM-controlled symlink as root
- Severity: Low · Verdict: PLAUSIBLE · Boundary: vmhelper ↔ Firecracker (infra attacker, post-escape; I8 hardening)
- Evidence: `hostd/vm/helper/session_linux.go:156` — the chroot dir is `os.Chown`ed to the jail uid (so the VMM owns it); `:692` — `memdump` does `unix.Open(filepath.Join(sess.chroot, "mem"), O_RDONLY|O_CLOEXEC)` as root with no `O_NOFOLLOW`/`openat2(RESOLVE_NO_SYMLINKS)`. A VMM that has escaped to the jail uid can pre-plant `chroot/mem` as a symlink; after a crafted "snapshot created" the helper opens the target as root and hands the fd to hostd.
- Already known: partially — same class as RT3-11/H11 (the helper trusting the VMM) which is disclosed; this specific path-follow is not listed.
- Impact: limited. The fd goes to hostd, which is already root-equivalent, and the key-scan reports only needle *names*, not contents; `attach`'s analogous `Mknod`+`Chown` is not readily exploitable because `Mknod` fails `EEXIST` on a pre-planted node without following. So this is hardening, not a live escalation. Marked PLAUSIBLE (needs a live escaped VMM). **If a verifier finds a path that turns this into a root file write or a disclosure to a lower-trust sink, it moves to the private advisory.**
- Fix: `openat2` with `RESOLVE_BENEATH|RESOLVE_NO_SYMLINKS` (or `O_NOFOLLOW` on the final component) for every helper-side open of a path under a jail-uid-owned chroot; `fchown` the fd rather than `os.Chown` the path.

## 8. Issue drafts

Filed 2026-12-12 as #891–#895 (label `audit-2026-12`; tracking #855), in the order below.


```
### Root vmhelper: authorize before reading, and cap connections (DoS hardening)
- Workstream: processes
- Severity: Medium · Verdict: CONFIRMED · Boundary: local uid → root helper (availability)
- Evidence: cmd/tw-vmhelper/main_linux.go:73 — socket is 0666; hostd/vm/helper/helper_linux.go:308-312 — ReadRequest (helperapi/api.go:402-404 allocates 1 MiB) runs before allowed(uid); helper_linux.go:216-227 — one goroutine per accept, no cap, no read deadline
- Already known: no
- What to change: in serveConn, call peerUID then allowed(uid) and refuse before the first ReadRequest; set a first-packet read deadline; add a total and per-uid concurrent-connection cap in Serve; reduce the initial read buffer or size it from a length prefix
- Done when: a new helper.TestServeConnRefusesBeforeRead (linux, no root: a fake peer that never writes is dropped after the deadline and holds no buffer; an unauthorized uid is refused without a 1 MiB allocation) passes; a cap test shows the (N+1)th concurrent connection is refused
- Suites to run: go test ./hostd/vm/helper/... (linux); make e2e-vm if available
- Labels: audit-2026-12, security, agent-ready
```

```
### vmhelper session.attach: publish sess.vol under the session lock
- Workstream: processes
- Severity: Low · Verdict: CONFIRMED · Boundary: vmhelper internal (availability)
- Evidence: hostd/vm/helper/session_linux.go:580-584 — vols.attach then sess.vol = a with no lock; cleanup() at :545 (cleaned.Do) reads sess.vol from the exit path
- Already known: no
- What to change: hold the session mutex across vols.attach → sess.vol assignment; if the session is already cleaned, release the just-attached volume in attach instead of relying on cleanup
- Done when: helper.TestAttachReleasesOnConcurrentCleanup (linux, no root: a session marked cleaned during attach leaves no busy volume entry and no mapper/loop/flock) passes
- Suites to run: go test ./hostd/vm/helper/... (linux)
- Labels: audit-2026-12, security, agent-ready
```

```
### Guest workerd runs as root in the guest — drop privilege or document
- Workstream: processes
- Severity: Low · Verdict: CONFIRMED · Boundary: B1 (within the workload's own VM)
- Evidence: guest/tw-guestd/main_linux.go:201,1009,1169 — workerd launched with no SysProcAttr.Credential; guestd is root PID 1; /dev/vdb (config drive with CtlToken) stays readable
- Already known: no
- What to change: EITHER run guest workerd as a dedicated unprivileged uid and make /dev/vdb root-only after readConfigDrive; OR document in docs/microvm.md and THREAT-MODEL that a workerd guest confers in-guest root and the CtlToken is not a control against that guest's own tenant. This is a needs-decision (behaviour change vs documentation).
- Done when (option A): guest.TestWorkerdNotRoot (linux guest build) asserts the workerd child's uid != 0 and that opening /dev/vdb as that uid fails; (option B): the threat-model table row for microVM-Linux states the guest workerd is root and the residual is scoped to the workload's own VM
- Suites to run: make e2e-vm / e2e-compat if available; otherwise build-only
- Labels: audit-2026-12, security, needs-decision
- Decision needed: run workerd unprivileged in-guest (more isolation, risk to snapshot/rewarm timing and to the volume-mount path which assumes root) vs document the current model (no code risk, but the CtlToken's value for workerd guests is nil). Recommendation: document now (option B) and schedule option A behind the microVM tier's next hardening pass; meanwhile the VM boundary already contains the blast radius, so no tenant is cross-exposed.
```

```
### hostd: bound guest-supplied stage keys and control connections
- Workstream: processes
- Severity: Low · Verdict: CONFIRMED · Boundary: host ↔ guest (availability)
- Evidence: hostd/vm/agent.go:270-280 — setGuestStages copies every key unbounded; agent.go:123-129 — acceptCtl has no concurrent-connection cap
- Already known: no
- What to change: accept only a known set of stage names or cap to ≤64 keys with a bounded key length; cap concurrent control connections per machine
- Done when: agent.TestSetGuestStagesBounded and agent.TestAcceptCtlConnCap (hermetic, no VM: a fake guest sending 10k stage keys / opening many connections is bounded) pass
- Suites to run: go test ./hostd/vm/... 
- Labels: audit-2026-12, security, agent-ready
```

```
### vmhelper: no-follow opens for every path under a jail-uid-owned chroot
- Workstream: processes
- Severity: Low · Verdict: PLAUSIBLE · Boundary: vmhelper ↔ Firecracker (I8 hardening)
- Evidence: hostd/vm/helper/session_linux.go:156 (chroot chowned to jail uid), :692 (memdump unix.Open follows symlinks), :590-593 (attach Mknod+os.Chown path)
- Already known: partially (RT3-11/H11 is the same "helper trusts the VMM" class, disclosed)
- What to change: use openat2(RESOLVE_BENEATH|RESOLVE_NO_SYMLINKS) (or O_NOFOLLOW on the final component) for every helper-side open under a chroot the jail uid owns; fchown the created fd rather than os.Chown the path
- Done when: helper.TestMemdumpNoFollow (linux, no root: a symlink planted at chroot/mem is not followed; the open fails rather than returning the target) passes; a FuzzHelperPaths covers the open/chown helpers
- Suites to run: go test ./hostd/vm/helper/... (linux)
- Labels: audit-2026-12, security, agent-ready
```


## 9. Proposed LEDGER rows

```
| H-vmhelper-sock-dos | Medium | Local uid | The root vmhelper socket is 0666 and serveConn reads a 1 MiB request before the uid check, with no connection/rate/deadline caps, so any local user can grow the root helper's memory until OOM takes every microVM | processes PR-02 | open | helper.TestServeConnRefusesBeforeRead (linux) |
| H-vmhelper-attach-race | Low | Infra | session.attach sets sess.vol outside the session lock; a concurrent VMM exit leaks the dm-crypt mapping and the volume stays busy until helper restart | processes PR-03 | open | helper.TestAttachReleasesOnConcurrentCleanup (linux) |
| H-guest-workerd-root | Low | Infra (post V8 escape) | The guest's workerd runs as root in the guest, so an escape reads its own CtlToken and ptraces guestd; bounded to the workload's own VM | processes PR-04 | open | guest.TestWorkerdNotRoot or a documented threat-model row |
| H-guest-stages-unbounded | Low | Infra (hostile guest) | setGuestStages and acceptCtl grow hostd memory on guest-supplied keys/connections | processes PR-05 | open | agent.TestSetGuestStagesBounded, agent.TestAcceptCtlConnCap |
| H-vmhelper-path-follow | Low | Infra (post VMM escape) | vmhelper memdump opens a VMM-owned chroot path with symlink following as root | processes PR-06 | open | helper.TestMemdumpNoFollow (linux), helper.FuzzHelperPaths |
```

(PR-01's row, `H-vmhelper-tenant-reach`, landed as **fixed** with #958.)
