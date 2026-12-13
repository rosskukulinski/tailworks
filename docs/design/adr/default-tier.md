# ADR-default-tier: The process tier is the default on every host; it is a sandbox against bugs, not a boundary against hostile code, and code its owner does not trust runs on the microVM tier, chosen per workload or per tenant

**Date:** 2026-12-13
**Status:** Proposed (branch `docs-adr-amendments`, issue
[#913](https://github.com/rosskukulinski/tailworks/issues/913); decided by
the maintainer on 2026-12-13, option (a) of the issue: the process tier
stays the default everywhere). Built: this records the default that ships
(hostd runs a workload on the process tier unless its tailworks.jsonc or
its tenant says `microvm`, `hostd/host.go`; the microVM tier is ADR-024 and
ADR-030) and the trust statement, which
[security-model.md](../../security-model.md) ("Isolation tiers"),
[INSTALL.md](../../INSTALL.md#isolation) and `security/THREAT-MODEL.md` §3
state since this change. Not built, and not decided here: a `tw deploy`
warning for an agent template or a public route on a shared process-tier
host, and the side-channel posture as a placement input (Consequences).

## Context

- [ADR-007](007-microvm-isolation-firecracker-host-side-tailscale.md)
  (2026-11-07) decided that tenant code runs in Firecracker microVMs.
  [ADR-023](023-linux-process-tier-sandbox.md) (2026-11-08) decided how the
  *process* tier is sandboxed on Linux and made that sandbox the default.
  Between the two the default tier became the process tier, on Linux and on
  macOS, and no record said so: the RFC's As built table lists it as
  "Differs" (§1, §4.8), [ADR-067](067-isolation-unit.md) records the unit
  of isolation and leaves the default open, and the 2026-12 ADR review
  called it the most consequential undocumented decision
  (`security/audit-2026-12/adrs.md` §3.4).
- **What the process tier is.** One workerd (or Node.js,
  [ADR-062](062-node-runtime.md)) process per workload, running as
  tailworks' own user inside a per-workload OS sandbox: Seatbelt on macOS,
  Landlock and seccomp on Linux. The sandbox confines what the process can
  read and write (its runtime and its own directories), which sockets and
  loopback ports it can reach, which syscalls it can make
  ([security-model.md](../../security-model.md), "What the process-tier
  sandbox confines"). It is what stopped RT-03 (a workload reaching mgmt's
  admin socket and every tenant's keys) and what the escape battery in
  `security/attacks/` holds against.
- **What it is not.** The shipped workerd has none of Cloudflare's
  in-process hardening: `Date.now()` is not frozen and `SharedArrayBuffer`
  exists, so an isolate has timers (#333); the V8 sandbox is off in the
  shipped builds (#338); nothing checks the host's SMT, KSM or kernel
  mitigations beyond a `tw doctor` warning (#334); the tier sets no CPU or
  memory limit beyond the V8 heap cap (#115). A V8 memory-safety bug or a
  speculative-execution attack by hostile code yields the workload's whole
  process, platform wrapper and `MAC_KEY` included (THREAT-MODEL §3.1), and
  a sandbox escape yields tailworks' user on the host.
- **The microVM tier exists and is one setting away.** Firecracker under
  its jailer on Linux with KVM, Virtualization.framework on macOS with
  Apple silicon (ADR-007 as amended, ADR-024, ADR-030): a VM per workload,
  node keys never in the guest, Durable Object storage on an encrypted
  volume. A workload asks for it with `"tier": "microvm"` in
  `tailworks.jsonc`; a tenant makes it the default for its workloads with
  `tw tenant set <tenant> --tier microvm`
  ([tailworks-jsonc.md](../../tailworks-jsonc.md), [microvm.md](../../microvm.md)).
  mgmt places such a workload only on a host that offers the tier (`503
  no_host` when none does) and a pinned host that cannot run it refuses
  (`409 tier_unavailable`, `mgmt/placement_service.go`); hostd never runs
  it on the process tier instead (`hostd/host.go`).
- `tw-hostd -default-tier` was removed in #530 because it was not an
  isolation floor: a workload's own tier always won, so the flag only
  changed what an unlabelled deployment got.
- **Why the question was asked.** The flagship use case is agents: code
  partly written by a model, fed inputs that are hostile by construction.
  The docs told operators not to run code they don't trust on the default
  tier without saying what to do instead, or why the default is what it
  is (#913).
- Not in scope: how tenants that don't trust each other share one
  process-tier host (hostd's shared-host checks and
  [security-model.md](../../security-model.md), "When a host is shared
  between tenants"), and the in-process side channels themselves
  (ADR-067 decision 2, #333).

## Decision

1. **The process tier is the default on every host and both platforms.**
   Nothing in the install, the host or the release changes it. Only the
   tenant's default (`tw tenant set <tenant> --tier microvm`) or the
   workload's own `"tier"` in `tailworks.jsonc` does, and the workload's
   own setting wins.
2. **The trust statement.** The process tier is a sandbox against bugs in
   code the operator trusts: their own apps, the templates, dependencies
   they chose, an agent whose code they wrote even when its inputs are
   hostile. It keeps a mistake or a compromised dependency from reaching
   other tenants' files, keys and sockets, tailworks' own sockets and the
   LAN. It is not a boundary against code written to escape: such code
   gets the workload's process and, past the sandbox, tailworks' user.
   Per-object guarantees inside a workload hold against JavaScript, not
   against a speculative read (ADR-067 decision 2). In the docs' words:
   the process tier is not a VM boundary; don't run code you don't trust
   on it.
3. **An operator who does not trust the code puts it on the microVM
   tier**, per workload (`"tier": "microvm"`) or per tenant (`tw tenant
   set <tenant> --tier microvm`). That is the whole answer: no second
   spelling, no per-host floor. The choice is never downgraded silently:
   a host that cannot run the tier refuses the deployment
   (`tier_unavailable`) and mgmt places it only on a host that offers it.
4. **The docs carry the statement wherever the tiers are introduced**:
   [security-model.md](../../security-model.md) "Isolation tiers",
   [INSTALL.md](../../INSTALL.md#isolation), [concepts.md](../../concepts.md),
   the README, and `security/THREAT-MODEL.md` §3. Where this ADR and they
   disagree, fix both.
5. **The side-channel posture is reported, not gated** (`tw doctor`
   `side_channels`; #334), and a second tenant on a process-tier host is
   admitted or refused by hostd's shared-host checks, which this ADR does
   not change.

## Alternatives considered

- **(b) microVM by default where KVM or Virtualization.framework is
  present, process tier only where neither is.** The strongest boundary
  for everyone who can have it. Rejected for now: a VM per workload costs
  100–500 MB and a cold start of about 0.6 s (28–100 ms from the snapshot
  pool, ADR-030) against milliseconds; a Linux host first needs `sudo tw
  host setup --microvm`; the Node runtime is process tier only (ADR-062);
  the microVM tier keeps Durable Object storage on its own encrypted
  volume, so it does not replicate to a DO bucket (ADR-056, ADR-060); and
  the tier a workload gets would depend on which host placement chose,
  which is a Breaking note for every existing install. The cost lands on
  everyone, including the single-operator laptop or VPS that is the common
  install, for a boundary most of them don't need. What would re-open it
  is under Consequences.
- **(c) a per-workload `"trusted": false` that forces the microVM tier,
  set by the agent templates.** Rejected: it is a second spelling of
  `"tier": "microvm"`, the templates would then fail to deploy on every
  host without the tier (most laptops before `tw host setup --microvm`),
  and whether code is trusted is the operator's judgement, not the
  template's.
- **A second workerd process per object class that calls out**, so that
  `MAC_KEY` leaves the process that runs tenant isolates (ADR-067,
  Alternatives). Not a choice of default tier: a hardening of the process
  tier that would double the process count and the per-instance sockets.
  Left open, independent of this decision.
- **Doing nothing (leave the default unrecorded).** Rejected: the docs
  warned about a default that no ADR had chosen, and an operator who did
  not trust the code was told what not to do without being told what to
  do.

## Consequences and residual risks

- The default costs nothing to run and runs everywhere tailworks does. The
  trust statement is one paragraph the docs repeat, with the one setting
  that changes the tier.
- **Residual: trusted code on a platform whose flagship workloads are
  agents.** On the default tier an agent's code is trusted code; its
  inputs are not, and the sandbox bounds what a misled agent can reach on
  the host, not what it can do with its own grants. An operator who runs
  code written by others, or generated code they did not review, has to
  choose the microVM tier themselves; `tw deploy` does not warn when an
  agent template or a public route lands on the process tier of a shared
  host. Not built, and left as work under #913 rather than decided here:
  that warning, and the host's side-channel posture as a placement input
  for multi-tenant hosts (#334 option 1 is a `tw doctor` check today).
- The in-process side channels (H-sidechannel-inproc, #333), the
  host-level ones (H-host-sidechannel, #334) and the V8 sandbox being off
  (#338) are disclosed in [security-model.md](../../security-model.md) and
  `security/LEDGER.md`; this ADR changes none of them.
- **What would change the verdict** and re-weigh (b): the microVM tier
  starting from the snapshot pool in under 50 ms on both platforms, with
  containers and the Node runtime available on it and Durable Object
  storage replicating from it; or a second multi-tenant operator for whom
  the process tier is the wrong default.
- Lesson: a default that the docs warn about needs its ADR the day it
  ships. ADR-023 recorded the sandbox and ADR-007 the VM; the choice
  between them went unrecorded for five weeks.
