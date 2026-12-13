Last update: 2026-12-12 19:20 PT. Template pins follow the root lockfile, with a check (#875).

## What changed

- Every template dependency that the root `package-lock.json` resolves is
  pinned to exactly that version (agents 0.35.0, ai 7.1.1, @ai-sdk/mcp
  2.0.110, @ai-sdk/provider 4.0.40, @ai-sdk/openai-compatible 3.0.100,
  @cloudflare/ai-chat 0.12.4, @earendil-works/* 1.8.0, zod 4.6.7 exact,
  @types/node 24.19.4). The Node-tier template's own deps follow
  `e2e/node/package-lock.json` (workflow 5.9.0, @workflow/world-local
  5.6.2, @ai-sdk/workflow 2.0.123, the release that depends on ai 7.1.1).
  Packages no lockfile has (@cloudflare/workers-types) and workspace links
  (@tailworks/*) aren't checked. No template has its own lockfile.
- `cmd/tw/templatepins_test.go`: `TestTemplatePinsFollowLockfile` fails on
  any difference; `TestTemplatePinDriftCatchesOlderPin` covers the checker.
  Verified by hand: editing agent's pin back to 0.34.0 fails the test.
- AGENTS.md (Definition of done, item 3) states the rule.
- docs/COMPAT.md, docs/node-tier.md and the pi-agent README name the
  versions now shipped. Left alone: the COMPAT heading anchor
  `#vercel-ai-sdk-ai-70177-…` (renaming it breaks links) and the undici row.

## Tests

- `make templates-typecheck`: ok. `make test-sdk`: ok.
- `make lint`: ok. `make test`: ok. `make changes-check`: ok.
- Not run: `make test-node` (nightly; e2e/node has its own lockfile already
  at these versions).
