Last update: 2026-12-22. Release notes get an optional hand-written Highlights section (#866, option 1).

## What's built

- `changes/highlights.md` (one per release, no front matter, no headings):
  `scripts/release-notes.sh` renders it first as `## Highlights`, under the
  title and before Breaking; without the file the section is left out.
  `--finalize` moves it to `changes/released/<tag>/` with the fragments, and
  the preview of a finalized tag reads it from there (release.yml's body).
- `internal/catalog/highlights.go`: `ParseHighlights` (rejects front matter
  and headings, so it can't pose as a Security section) and
  `MarkdownWithHighlights`; `changes notes -highlights FILE`.
- `check-changes.sh` and `TestRepoFragments` treat `highlights.md` as not a
  fragment (the test checks it with `ParseHighlights`).
- Docs: `changes/README.md` "Highlights (one per release)",
  `docs/RELEASING.md#release-notes` and step 2.

## Not done

- No `changes/highlights.md` for the next release: its content is the
  maintainer's to write at release time.
- The highlights go into the GitHub release body only, not the catalog
  entry or CHANGELOG.md (the issue scoped it to release-notes.sh).

## Tests

See the PR body.
