# ADR-013: Credentials: per-tenant WIF trust, scoped to auth keys for tailworks tags only; issuer key in KMS

**Date:** 2026-11-07
**Status:** Superseded in part by ADR-042 (2026-11-15): the WIF trust credentials and the issuer key (tailworks mints with a per-tenant OAuth client, scoped the same way). Accepted 2026-11-07. The scoping, the opt-in device credential and the key properties below still hold.
**Context:** SEC-1: `devices:core` on a single platform signing key amounts to device-admin over every tenant tailnet.
**Decision:** Each tenant has its own trust and subject. The scope is `auth_keys` limited to `tag:tw-*`. Device deletion uses a separate opt-in credential. Minted keys are single-use, preauthorized, ephemeral, and expire in ≤5 minutes.
**Amendment (2026-12-12, ADR review, issue #919):** "Per-tenant WIF trust"
and "issuer key in KMS" were built, then removed eight days later: ADR-042
mints with one OAuth client per tenant (or a Headscale API key, ADR-015),
and there is no issuer and no KMS. What stands from this decision is the
scoping: one credential per tenant, `auth_keys` limited to tailworks' tags,
device deletion by a separate opt-in scope, and single-use, preauthorized,
ephemeral keys that expire in minutes.
**Consequences (added 2026-12-12):** The per-tenant credential is the tenant
boundary at control (`security/THREAT-MODEL.md` B5); ADR-043 closed the hole
where two tenants' clients on one tailnet could mint each other's tags.
