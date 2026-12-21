# code-of-conduct-868

Closes #868 and #872.

## #868: code of conduct

- `CODE_OF_CONDUCT.md`: Contributor Covenant 2.1, the canonical text with
  its attribution, enforcement contact the maintainer's public GitHub
  profile email (option 2 on the issue).
- Linked from `CONTRIBUTING.md`, `docs/README.md` (the "change tailworks"
  role) and `.github/ISSUE_TEMPLATE/config.yml` (a contact link).
- Docs site: added to `TOP_FILES` in `site/.vitepress/config.mts` next to
  `SECURITY.md` and `CONTRIBUTING.md`, so it is a page
  (`/code_of_conduct`).

## #872: docs-site URL

Option 1: the site stays at `https://rosskukulinski.github.io/tailworks/`.
Checked `site/base.mjs` (VitePress `base` `/tailworks/`),
`.github/workflows/pages.yml`, `README.md`, `llms.txt` (links GitHub blob
URLs, which `TestLLMsTxt` enforces) and the npm `homepage` fields (the
repository README): all consistent, nothing to fix. No ADR records the
site; `site/base.mjs` does, so it now records the decision: github.io for
launch; a custom domain later uses GitHub Pages' redirect.

## Tests

- `make lint`: pass
- `make test`: pass
- `make site`: pass (134 pages, links and anchors OK; `code_of_conduct.html` built)

Not docs-only (`config.yml`, `config.mts`, `base.mjs`), so the full gates ran.
