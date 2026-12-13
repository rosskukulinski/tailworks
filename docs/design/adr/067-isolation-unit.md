# ADR-067: The workload is the unit of isolation, of the sandbox and of the identity root; the RFC's per-tenant, per-principal and per-object VM levels are not built

**Date:** 2026-12-12
**Status:** Accepted (2026-12-12), recording what has shipped since tailworks
0.1: one workerd (or Node) process per workload on the process tier
(`hostd/workload.go`), one microVM per workload on the microVM tier (ADR-024,
ADR-030), and the platform wrapper's per-instance `MAC_KEY`
(`hostd/gen/gen.go`). Built, with the results in the RFC As built rows
"§1, §4.8" and "§4.8" (the `isolation` levels: "Not built"),
[security-model.md](../../security-model.md) ("Isolation tiers", "Side
channels inside a workload") and `security/THREAT-MODEL.md` §3.1.
Backfilled from the 2026-12 ADR review (issue #918). This ADR records the
*unit*; the *default tier*, and what an operator who does not trust the
code does, was [#913](https://github.com/rosskukulinski/tailworks/issues/913)
and is decided in [ADR-default-tier](default-tier.md) (2026-12-13: the
process tier stays the default), not here.

## Context

- The RFC (§4.8) planned `isolation: "tenant" | "principal" | "object"`: a
  VM per trust domain, chosen per class, with per-object egress through a
  wrapper holding a request MAC.
- What was built: a deployment (a "workload") is one runtime instance, one
  workerd process (or one Node process, ADR-062) on the process tier and
  one microVM on the microVM tier, hosting the Worker, its plain Durable
  Objects and one isolate per facet object. The platform wrapper that holds
  `MAC_KEY`, the root of the per-object egress MACs, the caller seal,
  `hostCap` and the create ticket, is a binding in that same instance.
- The per-workload sandbox (Landlock and seccomp or Seatbelt, ADR-023; the
  jailer and the encrypted volume on the microVM tier, ADR-024) draws its
  boundary around the instance, and the lease (ADR-011, ADR-028), the
  deploy and rollback unit (ADR-046), secrets (ADR-034), placement
  (ADR-033) and replication (ADR-056) are all per workload.

## Decision

1. **The workload is the unit of isolation.** Tenants are separated from
   each other and from the host by the per-workload sandbox or VM; nothing
   finer is a security boundary. The RFC's `isolation` levels are not a
   config field; `"tier": "process" | "microvm"` per workload
   ([tailworks-jsonc.md](../../tailworks-jsonc.md)) is the only isolation
   choice, and a host without the tier refuses the deployment
   (`tier_unavailable`, `cmd/tw/doctor_microvm.go`). The default is the
   process tier on both platforms (ADR-007 as amended).
2. **Objects of one workload share its process (or VM) and its identity
   root.** Per-object properties (an object's own node, egress attribution,
   `getCaller()` in a sibling object, a sub-agent's `lim`) are enforced by
   the platform wrapper and hostd *inside* that process, so they hold
   against JavaScript, not against a speculative-execution attack by a
   sibling object ([security-model.md](../../security-model.md), "Side
   channels inside a workload"; #333).
3. **The sandbox's job is the host and the other tenants.** It confines the
   instance's filesystem, network (loopback to its own ports only, or the
   gVisor gateway in a VM) and syscalls; it does not separate the objects
   of one workload from each other.
4. **Secrets of other boundaries stay out of the instance.** Node keys,
   mint credentials and custody are hostd's and mgmt's (ADR-063, ADR-064),
   and hostd checks every MAC, seal and ticket against the key of the
   instance whose socket or listener the request arrived on.

## Alternatives considered

- **A VM per trust domain, the RFC's levels.** A VM per object or per
  principal costs 100–500 MB and KVM each (ADR-030 measured 0.6 s cold and
  28–100 ms from the snapshot pool) and multiplies the lease, deploy and
  placement units; a VM per class would still share it between the objects
  of the class. Not built; the microVM tier per workload is the coarse
  version, and ADR-032 gives each container its own VM.
- **A second workerd process per object class that calls out**, so that
  `MAC_KEY` leaves the process that runs tenant isolates. Not weighed
  before the 2026-12 audit; it would double the process count and the
  per-instance sockets. Left as an option: a hardening of the process
  tier, independent of the default ([ADR-default-tier](default-tier.md),
  Alternatives).
- **Per-object MAC keys instead of one per instance.** Does not help: an
  object that can read a sibling's memory reads any key in the process.
- **Doing nothing (leave the unit unstated).** The reviews found it was
  the single most consequential undocumented decision; this record is the
  minimum.

## Consequences and residual risks

- One deploy, one lease, one sandbox, one secret set and one placement
  decision per workload: the model every later ADR built on (034, 046,
  048, 053, 056, 060).
- A leaked `MAC_KEY` yields only what the attacker's own workload can do:
  egress as a sibling object, a sealed caller of its choice within the
  workload (`security/THREAT-MODEL.md`, "What a leaked `MAC_KEY` yields").
  Cross-tenant and cross-workload boundaries are elsewhere.
- Process-tier side channels (timers via `Date.now()` and
  `SharedArrayBuffer`; no V8 sandbox in the shipped workerd; no check of
  the host's SMT, KSM or kernel mitigations) are disclosed, not mitigated
  (#333, #334, #338). The trust statement is "The process tier is not a VM
  boundary. Don't run code you don't trust on it", and the microVM tier is
  the answer for such code.
- Residual: the default tier is the process tier for a platform whose
  flagship workload is agents. The default was decided 2026-12-13
  ([ADR-default-tier](default-tier.md): it stays the process tier, with the
  trust statement and the microVM tier as the answer for code the operator
  does not trust); a `tw deploy` warning for such workloads and the
  posture as a placement input are not built (#913).
