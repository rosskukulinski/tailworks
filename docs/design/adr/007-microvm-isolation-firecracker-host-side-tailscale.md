# ADR-007: microVM isolation (Firecracker) with a host-side "Tailscale NIC", tailvisor-style

**Date:** 2026-11-07
**Status:** Amended 2026-12-12 and 2026-12-13 (see below): the microVM tier
is built and opt-in per workload; the default tier is the process tier,
decided in [ADR-default-tier](default-tier.md). Originally: Accepted in
direction (Ross). Mechanism details are in Phase 2.
**Context:** workerd is not a hardened sandbox, and tenants from different tailnets share hosts. tailscale/tailvisor (BSD-3, experimental) already gives a VM a tailnet identity from a host-side tsnet node via TAP (Linux) or a vmnet socket (macOS).
**Decision:** Tenant code runs inside microVMs: Firecracker on Linux, Virtualization.framework for local dev on macOS. The VM's network is a host-side tsnet-backed NIC, derived from or shared with tailvisor's netd. The guest never holds tailnet keys.
**Amendment (2026-12-12, ADR review, issues #919, #908):** Tenant code does
not run in microVMs by default. The microVM tier is built as decided
(Firecracker under its jailer on Linux with KVM, Virtualization.framework on
macOS; ADR-024, ADR-030), with the host-side tsnet NIC, and the guest never
holds tailnet keys. It is opt-in per workload (`"tier": "microvm"` in
tailworks.jsonc); a host without KVM or Virtualization.framework refuses such
a deployment (`tier_unavailable`). The default tier is the process tier:
workerd (or Node.js) as a sandboxed process, Landlock and seccomp on Linux,
Seatbelt on macOS (ADR-023, which amends this ADR, and
[ADR-067](067-isolation-unit.md)). "macOS is a dev tier" no longer holds:
both tiers run on macOS. Whether the default should change, and what an
operator who does not trust the code should do, is an open decision
([#913](https://github.com/rosskukulinski/tailworks/issues/913)); until then `docs/security-model.md` states the limit ("The
process tier is not a VM boundary").
**Amendment (2026-12-13, issue #913):** The open decision above is closed:
the process tier stays the default on every host. The trust statement (a
sandbox against bugs in trusted code, not a boundary against hostile
code), what an operator who does not trust the code does (`"tier":
"microvm"` per workload, or `tw tenant set <tenant> --tier microvm` per
tenant) and the alternatives weighed are recorded in
[ADR-default-tier](default-tier.md). The 2026-12-12 paragraph stays as
written.
**Consequences:**
- Strong isolation, and the identity can't be stolen from inside the guest.
- Firecracker needs Linux and KVM, so hosted and Linux self-hosted are first-class, and macOS is a dev tier.
- How many objects share a VM (one VM per object vs per tenant with multiple NICs) is a Phase 2 decision.
