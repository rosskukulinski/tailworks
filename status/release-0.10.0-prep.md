# release-0.10.0-prep

Release-note prep for v0.10.0.

- Adds the fragments two PRs in this batch left out: `egress-header-cap-1122`
  (kind `security`, so the notes get a Security section and the update check
  flags the release) and `kill-push-timeout-1067` (`fix`). #1174, #1175 and
  #1178 change docs, release tooling and a test only, so they have none.
- Adds `changes/highlights.md`, a draft for the maintainer to edit.
- `sh scripts/release-notes.sh v0.9.0 v0.10.0` assembles Highlights,
  Breaking, Security, Features and Fixes as expected.
