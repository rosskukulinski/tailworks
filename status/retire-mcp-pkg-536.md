Last update: 2026-12-12. Retire `@tailworks/mcp` (issue #536, final step after #633 and #732).

## Done

- Deleted `js/packages/mcp` and dropped it from the workspace build
  (`package.json`, Makefile `js-build`), npm publishing
  (`scripts/npm-publish.sh`, `npm-publish.yml`), the release tarball check
  (`release.yml` npm pack), `scripts/release.sh`'s dist check and the
  vendored template roots (`scripts/template-roots.mjs`,
  `internal/release/roots_test.go`). `package-lock.json` regenerated with
  npm 10.
- Docs: `docs/RELEASING.md`, `js/packages/tailnet/README.md`.
- `cmd/tw/sourcehints.go`: an unresolved `@tailworks/mcp` import already
  got the rename fix (#732); wording now says "retired", with a test for the
  bare import.
- `changes/retire-mcp-pkg-536.md` (`kind: breaking`).

## Not done (maintainer)

- npm: deprecating `@tailworks/mcp` on the registry (`npm deprecate`) and
  removing its trusted publisher is a manual step.
