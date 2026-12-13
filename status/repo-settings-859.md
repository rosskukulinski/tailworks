Last update: 2026-12-13 PT. #859 repo settings done; Discussions turned off by maintainer decision.

# repo-settings-859

Issue #859 (repository page settings for launch).

## Done

- Description and the 11 topics were already set to the issue's values.
- The stale `v0.3.0` draft release no longer exists; `gh release list` shows no drafts.
- Discussions: the maintainer decided against them. They were on with no
  posts, and are now off (`has_discussions: false`). No categories or
  welcome post.
- Removed the two links into Discussions: the "Ask a question" contact link
  in `.github/ISSUE_TEMPLATE/config.yml`, and README's "Questions" line,
  which now points at Troubleshooting and the issue chooser.
- Homepage stays empty until the docs site exists, as the issue says.

## Tests

- `make lint-docs test-docs`: pass.
- Full `make lint test` not run: no Go, JS or script change; CI runs it.

## Left

- Social preview image is maintainer-only (#327).
