Last update: 2026-12-12 18:45 PT. Docs site (#856): VitePress over the repo's own Markdown, `make site`, a `site` CI job on every PR, and `pages.yml` to deploy on master. Pages itself isn't enabled yet.

## What's built

- `site/` holds only tooling: `package.json` + lockfile (npm 10), `base.mjs`
  (the URL base, `/tailworks/`; a custom domain (#872) changes this one line
  and adds `site/public/CNAME`), `.vitepress/config.mts`, `check-links.mjs`.
  `srcDir` is the repo root: `docs/**`, `README.md` (the home page),
  `SECURITY.md`, `CONTRIBUTING.md`, `CHANGELOG.md` and `security/*.md` are
  rendered in place. Nothing is copied. `dist/` and `cache/` are git-ignored.
- URLs: README.md becomes its directory's index, and paths are lowercased
  (`docs/INSTALL.md` is `/tailworks/docs/install`).
- Links: a relative link to a page goes to that page's URL. A link to any
  other repo path (`../scripts/get.sh`, `../status/`) is rewritten to its
  GitHub blob/tree URL at build time. The Markdown source isn't changed.
- Anchors: heading ids use `github-slugger`, with `-1` for a repeat
  (`docs/INSTALL.md` and `docs/microvm.md` both give `what-you-need` and
  `what-you-need-1`). `check-links.mjs` checks every in-site `#anchor`
  against the built HTML, including COMPAT.md's `<a id>` anchors.
- Raw HTML is handled the GitHub way: tags outside GitHub's allowlist (such
  as `<branch>` in prose) render as text, and `{{` is escaped, because
  VitePress compiles each page as a Vue template.
- Sidebar: generated at build time from `docs/README.md`'s sections, in
  order, so it can't drift. Nav: Docs, CLI reference, Compatibility,
  Changelog, GitHub. Local search. An "Edit this page on GitHub" link on
  every page. The footer has the licence and README's own disclaimer
  paragraph, read from README.md at build time.
- `make site` (npm ci in site/ on first use, then build and link check);
  `make site-dev` (live reload). It needs the npm registry the first time,
  so it isn't in `lint-docs`. CI's new `site` job runs it on every PR,
  docs-only included, and `ci-ok` needs it.
- `.github/workflows/pages.yml`: on push to master, `make site`, then
  upload-pages-artifact and deploy-pages.

## Findings

The anchor check found six links that were already broken on GitHub (stale
slugs after renames). They are fixed: `agents.md` and `COMPAT.md`
`#tws-mcp-server` (now `#tailworks-mcp-server`), `COMPAT.md`
`#cloudflare-agents-sdk-agents-0340` and
`#logs-metrics-and-traces-adr-observability`, `testing.md` `#twtailnettesting`
(twice), and `tailworks-jsonc.md` `wrangler.md#without-a-twjsonc`.
#987 fixed the same slugs on master; after the merge this branch's docs/
matches master.

## Still to do (not this branch)

- Enable Pages with source "GitHub Actions":
  `gh api -X POST repos/rosskukulinski/tailworks/pages -f build_type=workflow`.
  Then run `pages.yml` (push to master or workflow_dispatch).
- The README link to the site (item 9 of #862) belongs after the first
  deploy.
- `npm audit` flags vite 5 / esbuild in VitePress 1.6.4. The advisories are
  about the dev server; CI and Pages only run `vitepress build`.

## Tests

- `make site`: OK (121 pages). Deliberate breaks in `docs/kv.md`, then
  reverted: `[a](nope.md)` and `[c](../scripts/nope.sh)` fail the build
  ("2 dead link(s) found"); `[b](INSTALL.md#no-such-anchor)` fails
  `check-links.mjs` ("no #no-such-anchor on that page").
- `SITE_BASE=/ make site`: OK, with links at `/docs/...`.
- `make lint`: OK. `make test` (on mbp via mbp-test.sh): exit 0, no FAIL. `make test-docs`: OK.
- After merging origin/master (#980, #975 with docs/faq.md): `make site` OK (122 pages), `make lint-docs test-docs` OK.
- After merging origin/master again (#987, #983, #977, #981, #985): the docs/
  files merged cleanly to master's version; `make site` OK (123 pages),
  `make lint-docs test-docs` OK.
- Browsed the built site with `vitepress preview`: home page with the demo
  GIF, sidebar, search results.
