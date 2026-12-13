Last update: 2026-12-12. #955 and #861: COMPAT rows for the Cache API, Rate limiting, Secrets Store and Dynamic Workers; docs/alternatives.md re-verified after celld's archiving and workerd.dev's launch.

## Findings

- Cache API: tailworks' generated workerd config has no `cacheApiOutbound`, so `caches.default.put()` and `match()` throw "No Cache was configured" in the Worker and in a facet object (seen in `hostd/gen:TestEgressSink`'s probe; the test now asserts it). `tw dev` runs the same hostd code. Row: ❌.
- `ratelimits`, `secrets_store_secrets`, `worker_loaders`: `tw deploy` warns "no such binding" and the env name is undefined; `cmd/tw:TestWranglerWarnings` now covers all three. Rows: ❌.
- alternatives.md: every external link returns 200 (curl, 2026-12-12) except the dropped celld `docs/guarantees.md` (404). Quotes checked against workerd.dev, the workerd, celld, OpenOrange, Rivet, Coolify, Dokploy and tsidp READMEs, and the Cloudflare and Tailscale pages linked. Changed: workerd row (quick start, cluster, services), celld row (archived), OpenOrange (Rivet Cloud, Worker Loader partial), Rivet (Rust runtime), the bullets and the Upstream section. The README's second paragraph doesn't name celld, so only docs/README.md and llms.txt were reordered.

## Tests

See the PR.
