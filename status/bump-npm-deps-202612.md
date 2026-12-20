# bump-npm-deps-202612

Minor and patch npm updates for December 2026. This replaces Dependabot PR #1078.

- Root: `agents` 0.37.1, `@cloudflare/ai-chat` 0.13.0, `ai` 7.1.15,
  `@ai-sdk/*` patches, `@earendil-works/*` 1.10.0, `typescript` 7.1.2,
  `mcp-handler` 2.6.0, `@cloudflare/workers-oauth-provider` 1.5.0,
  `postgres` 4.3.0, `@types/node` 24.19.5.
- e2e/node: `workflow` 5.13.1, `@workflow/world-local` 5.7.2,
  `@ai-sdk/workflow` 2.0.137, and the `ai` / `@ai-sdk` versions above.
- e2e/vitest: `@cloudflare/vitest-plugin` 1.13.0.
- Template pins follow the lockfiles (`TestTemplatePinsFollowLockfile`), and
  the version tables in `docs/COMPAT.md` follow them too
  (`TestCompatPinnedVersions`, plus two heading anchors).
- Held back: `@modelcontextprotocol/client` and `server` stay at 2.4.0, and
  `sdk` stays at 1.32.2, because `agents` 0.37.1 pins those exact versions as
  peers. Not bumped: the majors `fast-check` 5 and `@types/node` 26 (the
  Dependabot config ignores the latter).
- Lockfiles are written with npm 10.9.
- workerd isn't in this PR. It moves in #1151.

## Tests

All runs were on mini.

- `make lint`: pass.
- `make test`: test-go passes except `./docs`. That failed on the stale COMPAT.md
  versions, which this branch now fixes, and `go test ./docs/ ./cmd/tw/` passes
  after the fix. `make test-js`: pass.
- `make templates-typecheck test-sdk`: pass.
- `make test-vitest`: pass. `make e2e-local`: pass. Both failed on #1078.
