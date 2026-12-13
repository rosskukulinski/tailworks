# prelaunch-newcomer-contradictions

Last update: 2026-12-12 PT. Fixed the cross-file contradictions on the newcomer path (#864).

## What changed

Every row of #864's table:

- `docs/demo.md`: the demo's grants come from `internal/demogrant` because
  they carry `tools` and `limits`, which `tw deploy` never writes (it writes
  only the plain caller grant for a new tag). The template's
  `example.com/cap/mcp` is named as the app's own capability, distinct from
  `github.com/rosskukulinski/tailworks/cap/mcp` for tailworks' MCP server.
  The asset table lists only the cast and GIF that exist; the MP4 and
  screenshot steps stay as recipes; the recording provenance is one note.
- `docs/troubleshooting.md`: the caller-grant sentence matches
  `cmd/tw/policyapply.go` (offered only for a new tag); the codesign /
  quarantine fix is labelled macOS.
- `CONTRIBUTING.md`: master requires `ci-ok`, not an up-to-date branch (as
  AGENTS.md says).
- `README.md`: Cursor is per project for `tw agent setup`.
- `docs/concepts.md`: the microVM link is labelled `microvm.md`; a new
  `### netd` entry, linked from the first use in dev-debugging.md,
  INSTALL.md, troubleshooting.md and SECURITY.md.
- `docs/upgrading.md`: version examples are `<version>` placeholders.
- `docs/README.md`: "Tailscale's Aperture", linked as in alternatives.md.
- `docs/COMPAT.md`: "the core `tw` skill and nine task skills".
- `docs/agents.md`: the in-page link to "tailworks' MCP server" used a
  stale anchor (`#tws-mcp-server`); fixed. `docs/COMPAT.md`'s `tw-mcp` row
  still links `agents.md#tws-mcp-server` (left for the anchors work, to keep
  the COMPAT edit to one line).
- Two more contradictions found while writing the FAQ (#857):
  `docs/tailworks-jsonc.md` said the caller grant is Tailscale-only, but
  `mgmt/callergrant.go` writes it on Headscale too
  (`TestCallerGrantRule/Headscale_accepts_autogroup:member`), as
  headscale.md says; `docs/wrangler.md` listed TCP `connect()` as missing,
  but COMPAT.md and the README list it as working.

## Tests

- `sh scripts/docs-only.sh`: docs-only.
- `make lint-docs test-docs`: pass.
- `git grep -n "never writes who may call"`: nothing.
