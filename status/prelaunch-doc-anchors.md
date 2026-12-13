# prelaunch-doc-anchors (#860)

Last update: 2026-12-12. Fixed seven broken in-repo anchors and the dead celld link, and added an anchor-aware link test.

## What changed

- `docs/anchors_test.go`: `TestDocLinkAnchors` checks every relative
  `file.md#anchor` and `#anchor` link in `README.md`, `CONTRIBUTING.md`,
  `SECURITY.md`, `docs/*.md`, `security/*.md` and the template READMEs
  against the target's heading slugs (duplicates numbered `-1`, `-2`) and
  explicit `<a id>` / `<a name>`. It skips code fences and code spans.
  `TestAnchor` is the slugger's table test.
- `docs.Anchor` now drops inline `<a …>`/`</a>` tags and link targets
  before slugging, as GitHub does (`wrangler.md`'s `<a id="vite">`
  headings slugged wrong before). `docs/cli.md` is unchanged.
- Fixed links: `docs/testing.md` (2), `docs/COMPAT.md` (3), `docs/agents.md`,
  `docs/tailworks-jsonc.md`.
- `docs/alternatives.md`: the celld `guarantees` link now points at the
  file in the archived repo at the last commit that had it (8702f6d). #861
  rewrites the row.

## Tests

The new test failed on the old tree with exactly the 7 links from #860 and
passes after the fixes. See the PR for the full run.
