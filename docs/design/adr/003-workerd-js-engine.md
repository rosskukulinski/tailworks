# ADR-003: workerd as the JS engine

**Date:** 2026-11-07
**Status:** Accepted (Ross). Apache-2.0, Workers/DO API compatibility.
**Context (added 2026-12-12, from the 2026-12 ADR review):** The runtime had
to run existing Workers and Durable Objects code unmodified (ADR-001).
workerd is Cloudflare's open-source Workers runtime, Apache-2.0, with the
Workers and DO APIs; no other engine has them.
**Decision:** workerd is the JS engine. tailworks runs it as a child process
per workload and generates its configuration (`hostd/gen`).
**Consequences (added 2026-12-12):** Compatibility is as good as the pinned
workerd's ([COMPAT.md](../../COMPAT.md); the pin is bumped under ADR-041 §6).
The costs, as the review found them: every `serve` runs with
`--experimental`, because facets, cluster mode, Python snapshots and
Workflows sit behind that flag; the open-source build ships without
Cloudflare's isolate hardening (no frozen clock, no V8 sandbox; [#333](https://github.com/rosskukulinski/tailworks/issues/333),
[#338](https://github.com/rosskukulinski/tailworks/issues/338)), so the process tier is a sandbox against bugs and not a
boundary against hostile code ([ADR-067](067-isolation-unit.md)); and the
parts tailworks depends on churn weekly upstream while the project opens no
upstream PRs, so every gap is carried locally.
