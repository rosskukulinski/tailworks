# release-v0.9.0

Release v0.9.0, cut on 2026-12-13 after the night's audit-2026-12 wave.

- `scripts/release-notes.sh --finalize v0.8.0 v0.9.0`: 43 fragments moved to
  `changes/released/v0.9.0/`, catalog entry `internal/catalog/releases/v0.9.0.json`,
  CHANGELOG.md re-rendered.
- `VERSION` and `node scripts/npm-versions.mjs --set 0.9.0`.

## Tests

- `sh scripts/release-check.sh v0.9.0`: ready to tag.
- `make lint`: pass.
- `go test ./internal/catalog/... ./cmd/tw -run 'TestNPMVersions|TestTemplatePins|TestCLIReference'`: pass.
- release.yml rehearsal on master 49100876106 (see the PR for its results).
