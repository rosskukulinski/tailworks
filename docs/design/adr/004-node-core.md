# ADR-004: Node core: Go (tsnet) now, keep it swappable for tailscale-rs

**Date:** 2026-11-07
**Status:** Withdrawn (2026-12-12). The Go tsnet core is the design and no
seam is kept; see the amendment below. Originally: Proposed.
**Context:** tailscale-rs (v0.7.1, preview, BSD-3) lacks app caps, MagicDNS, Serve and Services. tsnet has workload identity federation, WhoIs+CapMap, and Services. Ross suggested JS support for tailscale-rs as a separate DX project.
**Decision:** The host's tailnet layer goes behind an internal interface. Go tsnet is the reference implementation, and tailscale-rs is tracked as a future core and a separate JS-bindings project.
**Amendment (2026-12-12, ADR review, issue #919):** Withdrawn. The internal
interface was never built. netd reaches into `tailscale.com` internals
(`ipn`, `wgengine/filter`, `health`, `net/netns`, `derp`) and gVisor, and
`go.mod` pins `tailscale.com` to a main commit for that reason, so a second
core could not be swapped in; tailscale-rs is not tracked. Which
`tailscale.com` ref tailworks follows, and the gate a bump must pass, is an
open decision ([#917](https://github.com/rosskukulinski/tailworks/issues/917)).
**Consequences (added 2026-12-12):** The tailnet layer is Go tsnet for good.
netd, the host and `tw dev` use tsnet, `ipn` and gVisor internals directly,
and pay for it at every `tailscale.com` bump ([#738](https://github.com/rosskukulinski/tailworks/issues/738), [#746](https://github.com/rosskukulinski/tailworks/issues/746)).
