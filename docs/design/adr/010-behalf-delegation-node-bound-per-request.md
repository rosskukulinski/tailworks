# ADR-010: On-behalf-of and delegation as node-bound, per-request, single-hop assertions; no bearer tokens

**Date:** 2026-11-07
**Status:** Deferred, not built (2026-12-12; see below). Originally: Accepted.
**Context:** SEC-2: A's Biscuit could be re-bound and replayed by any recipient. SEC-6/DX-H8: on-behalf-of was fixed per object. OSS-10: Biscuit has little ecosystem uptake.
**Decision:** The sending netd signs an assertion bound to the sender node, with the receiver node as its audience, a 60 s TTL, an `act` chain (RFC 8693 shape) and pairwise subjects. Sub-agent narrowing is primarily network-enforced: the child node gets tags ⊆ the parent's. Values finer than tags, such as a "$50" limit, live in the assertion until Tailscale offers per-node cap values.
**Amendment (2026-12-12, ADR review, issue #919):** Not built. No
per-request assertion, `act` chain or `Tailnet-Assertion` header exists; a
receiver sees the calling node, not the human it acts for (RFC As built row
"§4.6, §6"; `security/THREAT-MODEL.md`). The SDK surface that assumed it
(`actingFor`, `chain`, `forward()`) was hidden in [#471](https://github.com/rosskukulinski/tailworks/issues/471). What was
built is the network-enforced half: a child node's tags are a subset of its
parent's, and the node certificate makes the parent's `lim` real at every
receiver (ADR-025). When the question returns (hosted MCP clients over
public ingress, ADR-029's tsidp deferral), write a new ADR rather than
reviving this one: the caller model has changed since (WhoIs seals, service
bindings, public requests with no identity).
**Consequences (added 2026-12-12):** Per-human attribution inside an agent
chain is not available; audit and policy act on nodes. Nothing shipped
depends on this ADR.
