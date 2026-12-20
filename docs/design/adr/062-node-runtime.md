# ADR-062: The Node runtime is an opt-in host process in the process-tier sandbox, with one tailnet identity per deployment, not a tier inside the microVM

**Date:** 2026-12-12
**Status:** Amended 2026-12-19 (see below): decision 6 is replaced; the
microVM tier runs `runtime: "node"`. Accepted (2026-12-12), recording a decision built and shipped
since tailworks 0.2.0 (`"runtime": "node"`; M9 in `STATUS.md`). Built:
`hostd/node.go`, `js/packages/node`, the `node-workflow` template. Results
and limits: [node-tier.md](../../node-tier.md), RT-08 in
`security/RED-TEAM.md` (Fixed/partial), `make test-node`,
`hostd:TestSignCallerFormat`, `hostd:TestParseProxyAuth`. Backfilled from
the 2026-12 ADR review (issue #918): ADR-022 sketched the runtime as "an
opt-in Node process tier inside the microVM", and what shipped had no
record of its own.

**Amendment (2026-12-19, issue #972, decided by the maintainer on
2026-12-12 in [#972](https://github.com/rosskukulinski/tailworks/issues/972)):**
Decision 6 is replaced. The microVM tier runs `runtime: "node"`:
- **Node.js lives in the shared guest image** (`guest/build-image.sh`):
  Node 24 LTS, the official nodejs.org linux-x64/arm64 tarball, pinned by
  sha256 in `guest/inputs.sh`, with its license in the image
  (`/usr/share/doc/nodejs/LICENSE`) and its version and origin in the
  image's `manifest.json` (`"nodejs"`). There is no second rootfs, and Node
  apps don't run in container mode (container guests hold no secrets, and
  the app needs its caller key).
- **The caller key and the egress proxy stay on the host.** hostd signs
  `x-tw-caller` before it hands the request into the guest, and the guest's
  `HTTP(S)_PROXY` is hostd's per-deployment proxy on the gVisor gateway's
  egress port (`proto.EgressNode`). The gateway resets every other
  connection, so a Node app in a microVM reports `egress enforced` on
  every host. Both secrets are fresh for every VM boot. tw-guestd runs the
  app as the guest's unprivileged user and restarts it on exit.
- **Memory:** the guest keeps the host-wide VM memory (`-vm-mem-mib`,
  default 512 MiB), and the app's V8 heap is capped at 60% of the guest's
  RAM (`--max-old-space-size`) unless `node.args` or `NODE_OPTIONS` set a
  cap. There is no per-workload memory setting yet; it can come later.
- Node guests boot cold (the warm pool and snapshots are warmed for
  workerd), `node.listen: "unix"` is refused in the tier, and secrets are
  refused as for every microVM workload. Built: `hostd/nodevm.go`,
  `guest/tw-guestd/node_linux.go`, `guest/proto/node.go`;
  `e2e/vm:TestNodeVM` ([node-tier.md](../../node-tier.md#in-a-microvm)).

The decisions and residual risks below are left as written on
2026-12-12; where they say the microVM tier has no Node runtime, this
amendment supersedes them.

## Context

- Some agent SDKs need a real Node.js (`node:vm`, child processes, native
  modules) and cannot run in workerd. ADR-022 planned an opt-in Node tier
  *inside the microVM* (estimated L, 6–10 eng-weeks), with one identity per
  process because a Node process measured ~100 MB and ~90 ms per agent.
- Node inside the Firecracker guest needs a Node build in the guest image
  and a vsock ingress and egress path for a second runtime; neither existed
  when the first Node apps (Vercel Workflow, the AI SDK) were wanted, and
  the microVM tier needs KVM or Virtualization.framework, which a cheap VPS
  or an Intel Mac lacks.
- The platform's egress rule (ADR-019: netd owns all egress) is enforced
  for workerd by the platform wrapper and a loopback-only sandbox. A Node
  process is an ordinary process with the host user's network unless
  something confines it (RT-08 found exactly that in the first version).

## Decision

1. **`"runtime": "node"` runs one supervised `node` process per deployment
   on the host**, in the process tier's sandbox (Landlock and seccomp on
   Linux, Seatbelt on macOS; ADR-023), with **one tailnet identity**: the
   workload node. There are no per-object nodes in this runtime
   (`hostd/node.go`). A Node process costs ~70 MB (plain app) to ~320 MB
   (Vercel Workflow and the AI SDK) of RSS, so it suits a few long-lived
   services per tenant, not one per object.
2. **Ingress.** The workload node's netd does WhoIs and strips client
   identity headers; hostd adds a signed `x-tw-caller` (HMAC under a
   per-process key, with a nonce against replay, and `callerObjectId` and
   `lim` for a tailworks object narrowed by its node certificate) and
   forwards to the app on `127.0.0.1:PORT` or a unix socket.
3. **Egress.** Each process gets its own HTTP proxy on loopback with a
   per-start credential (`HTTP_PROXY`, `HTTPS_PROXY`, `NODE_USE_ENV_PROXY=1`).
   The proxy hands every request to netd, which dials from the workload
   node under the ADR-019 guard; `CONNECT` tunnels are raw TCP from the node
   (`netd.Registry.DialEgress`) and are reset on kill. Both secrets are
   fresh for every process start and live only in that process's
   environment.
4. **Enforcement is the sandbox's.** Under Landlock ABI ≥ 4 or Seatbelt the
   app may connect only to its own port and the proxy's, so the proxy is a
   boundary. Elsewhere it is cooperative: hostd reports `egress unenforced`
   in `tw status`, `tw doctor` warns (`node_egress`), and a Node deployment
   on a host without any process sandbox that serves other tenants is
   refused (`egress_unenforced`) unless the operator runs the host with
   `--insecure-shared-host`.
5. **`@tailworks/node` closes the accidental bypasses in-process**
   (`enforceEgress()`, `installGlobalDispatcher()`: `net`/`tls` connects
   become `CONNECT` tunnels, direct DNS and UDP fail with
   `forbidden_destination`). It runs inside the app, so hostile code can
   undo it: defence in depth, not a boundary.
6. **The microVM tier refuses `runtime: node`** (`hostd/bundle/bundle.go`:
   "runs in the process tier only (the microVM guest has no Node.js yet)").

## Alternatives considered

- **Node inside the microVM, as ADR-022 sketched.** The strongest boundary:
  the guest's only network is hostd's gVisor gateway (M8), so raw sockets
  go nowhere. Not built: it needs Node in the guest image, KVM on every
  host that runs Node apps, and the guest's vsock ingress for a second
  runtime. It stays the right home for Node code the owner does not trust,
  and decision 6 keeps the door open rather than shipping an unsandboxed
  guest.
- **No Node runtime: Node SDKs only as tailnet clients.** Loses Vercel
  Workflow and AI SDK apps running *on* the platform with a tailnet
  identity, which ADR-022 wanted and the `node-workflow` template ships.
- **Node under the egress proxy with no sandbox** (what first shipped).
  RT-08 rated it High: raw sockets bypass ADR-019. Superseded by decision 4
  when the Linux sandbox (ADR-023) and the Seatbelt profile landed; the
  cooperative case is disclosed and refused on shared hosts.
- **One Node process per object.** 70–320 MB of RSS per process rules it
  out; identity per deployment, as ADR-022 measured and decided.

## Consequences and residual risks

- A Node app has no per-object identity, no facets and no Durable Object
  alarms of its own; `getCaller()` arrives as a signed header, not as a
  WhoIs the app performs.
- Egress containment is as strong as the process sandbox: enforced on Linux
  with Landlock ABI ≥ 4 and on macOS under Seatbelt, cooperative on older
  kernels and under `-sandbox seatbelt-legacy`. `tw status` and `tw doctor`
  say which case a host is in; the operator sees `enforced` only under
  Landlock ABI ≥ 4.
- Child processes inherit the sandbox; a unix-listen app keeps `AF_UNIX`
  (ADR-023's gap), and on Landlock ABI < 9 tailworks' own sockets refuse
  sandboxed peers themselves.
- Memory: `--max-old-space-size` (default 2048 MiB) caps the heap; CPU is
  not limited ([security-model.md](../../security-model.md), "Availability
  between tenants").
- Residual: on a host without a sandbox the guarantee is attribution, not
  confinement, so such hosts refuse Node apps when they serve more than one
  tenant. Node inside the microVM remains the way to run Node code the
  owner does not trust, and is not built.
