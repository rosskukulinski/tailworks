# ADR-002: Self-hosted OSS first; Headscale-compatible where feasible

**Date:** 2026-11-07
**Status:** Accepted (Ross). A hosted offering is not precluded.
**Context (added 2026-12-12, from the 2026-12 ADR review):** tailworks was
designed as a Tailscale-native runtime (ADR-001). The design-phase question
was whether it should ship first as a hosted service or as software an
operator runs on their own hosts and tailnet, and whether it should work
against Headscale as well as Tailscale's control plane.
**Decision:** Ship as self-hosted open-source software first. Where
feasible, keep it compatible with Headscale (ADR-015). A hosted offering is
not precluded.
**Consequences (added 2026-12-12):** The operator owns every secret, which
is what let ADR-042 drop WIF and mint with a plain OAuth client. Headscale is
a second control plane in every design since, and the only place stock-client
version skew has shown up ([#738](https://github.com/rosskukulinski/tailworks/issues/738), [#746](https://github.com/rosskukulinski/tailworks/issues/746)). The hosted case (RFC
§4.4) stays unevaluated; every later ADR assumes self-hosted.
