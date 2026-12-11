Last update: 2026-12-09 22:10 PT. Step 2 of #536: `@tailworks/tailnet/mcp`, with `@tailworks/mcp` as a re-export.

# sdk-tailnet-mcp-536

Issue #536 step 2 (step 1, dropping `./runtime`, landed in #633; see
`status/sdk-drop-runtime-export.md`).

## What changed

- `@tailworks/tailnet` exports `./mcp` and `./mcp/budget-do`. The code moved
  from `js/packages/mcp/src` (`index.ts` → `mcp.ts`, `oauth.ts` →
  `mcp-oauth.ts`, `budget-do.ts` → `mcp-budget-do.ts`) and imports
  tailnet's own modules instead of the package. Neither is on the `.` entry,
  so Node consumers of `testing/dev` never load `node:async_hooks` or
  `cloudflare:workers`. The tests moved to `js/packages/tailnet/test/mcp*.test.js`.
- `@tailworks/mcp` is a deprecated re-export (`export *` of each subpath),
  still pinned to the same tailnet version, with a test that its bindings are
  identical. `scripts/template-roots.mjs` keeps vendoring it while it is
  published, so apps from older templates still deploy offline.
- `mcp` and `ai-agent` templates, `e2e/sdk` apps and the docs (COMPAT, RFC,
  ADR-022, ADR-035, errors, mcp-public, testing, wrangler, READMEs) use the
  new path. `TwBudget` keeps its name.
- `tw` build errors: `Could not resolve "@tailworks/mcp…"` now gets the fix
  "import from @tailworks/tailnet/mcp" (`cmd/tw/sourcehints.go`).
- `changes/sdk-tailnet-mcp-536.md` (`kind: feature`, with the migration line).

## Left for later

Retire `@tailworks/mcp` one release later (`kind: breaking`): delete
`js/packages/mcp`, its lines in `Makefile` js-build, root `package.json`
build, `scripts/npm-publish.sh`, `release.yml` npm pack,
`scripts/template-roots.mjs` and `internal/release/roots_test.go`.

## Tests

- `make lint`: ok.
- `make test` (on mbp): all ok except `TestCLIOAuth` (kill step took 4.5 s
  on the loaded runner); `go test ./cmd/tw -run 'TestCLIOAuth$'` rerun: ok.
- `npm test` (tailnet 65, mcp shim 1, node, create-tailworks): ok.
- `go test ./internal/release/... ./cmd/tw -run TestSourceCheckoutHints`: ok.
- `make templates-typecheck`: all templates ok.
- `make test-sdk`: ok (CreateMcpHandlerWithTailnet, McpHandlerWithTailnet, …).
- `make test-vitest`: 9 passed (includes the mcp template).
- `make changes-check`: ok.
- `make demo-test`: inconclusive. Locally the mcp template built and deployed, then the Headscale "laptop" container could not reach any demo node (hung at step 5); mbp has no Docker (skipped).
- `make e2e-compat`: skipped; no compat row uses `@tailworks/mcp`, and it
  needs the real tailnet.
