# ADR-025: Node certificates make spawn `lim` real; audit provenance; host token

**Date:** 2026-11-08
**Status:** Accepted (implemented, tailworks rt-fixes), from red-team findings RT-01/02/03. **Verified live** by red-team pass 2 (2026-11-08) against the installed Linux release: RT-01/02/03/05/06/08 hold; the attack suite is cross-compiled and runs in CI (`security/attacks/`). See tailworks `security/RED-TEAM.md` §Pass 2.
**Context:** Spawn `lim` was validated but never bound to the child's identity, so receivers saw full policy caps: least-privilege delegation was cosmetic, and e2e check (d) only proved a child existed. Tenant code could write privileged audit kinds into the valid hash chain. mgmt's socket trusted same-uid peers.
**Decision:** mgmt signs an ADR-010 node certificate `{tenant, objectID, stableNodeID, tags, lim, parent, root, exp}` with a per-tenant Ed25519 root at `ready` (and again after re-mint). The receiving netd fetches and verifies the sender's cert and computes `effectiveCaps = CapMap ∩ lim`, failing closed. Tenant `audit()` yields only `tenant_note` with netd-assigned fields; privileged kinds require the host token. A per-host bearer token (0600, rotated on `tw up`) is required on every mgmt socket request. e2e check (d) now asserts the child's denial.
**Amendment (2026-11-24, #331):** a node can send a moment before its host's `ready` report reaches mgmt, so before the cert exists; a receiver would then treat it as a non-object. The sender's host now holds each object's egress until mgmt has accepted a `ready` report for the node's current stable ID (bounded; `identity_pending` on timeout or a failed report, never sent un-narrowed), and receivers cache a "no cert" answer for 2 s, not 60 s.
**Consequences (added 2026-12-12, from the 2026-12 ADR review):** Closed
RT-01: `lim` is enforced at every receiver (`CapMap ∩ lim`), verified live.
The [#331](https://github.com/rosskukulinski/tailworks/issues/331) race was fixed inside the model (`identity_pending`) rather
than around it. A child node costs a certificate fetch and verification at
the receiver, and a node that sends before its `ready` report lands waits,
bounded, instead of being treated as a non-object.
**Lesson:** acceptance tests must assert the *security outcome*, not the existence of the mechanism.
