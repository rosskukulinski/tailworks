Last update: 2026-12-12 16:30 PT. Launch-readiness review of the public tree at 9842ef7e (v0.8.0 on master, v0.7.0 the latest published release). Review only: no docs or code changed on this branch; the findings are GitHub issues #856–#872 and a refreshed checklist in #327.

# Launch readiness review (2026-12-12)

## Scope

What a developer meets when the project is posted publicly: README, the
docs map, INSTALL, troubleshooting, upgrading, concepts, alternatives,
demo, agents, CONTRIBUTING, SECURITY, the templates and their READMEs,
the npm package pages, the GitHub repository metadata, the release and
install path, `tw help`, and `tw docs`. Security and architecture are a
separate review stream (`audit-2026-12`) and were not re-reviewed here.

Labels: every issue from this review carries `pre-launch`, plus
`agent-ready` when nothing is left to decide or `needs-decision` when
the maintainer has to choose. Tracking: #327.

## What was checked, and how

| Check | Command / method | Result |
|---|---|---|
| In-repo links and anchors | a script over every `.md` in README, docs/, security/, templates, packages (1 500 links, 566 files), GitHub's slug rule | 7 broken anchors, all `tw`→`tailworks` or version-bump residue (#860); 0 missing files |
| External URLs | `curl -sIL` on the 226 unique URLs in those files | 1 dead: celld's `docs/guarantees.md` (repo archived 2026-12-10) (#860, #861) |
| The no-tailnet quick start as written | `npx -y tailworks@latest init hello && cd hello && npx -y tailworks@latest dev` in an empty temp dir | `init` 6.4 s wall; `tw dev` ready in 1.1 s; 8787 was busy on this machine and `tw dev` picked a free port and said so |
| CLI first contact | `go build ./cmd/tw`; `tw help`, `tw init --list`, `tw doctor`, `tw docs ls/search/show` | help and template list read well; `tw docs show README` opens the docs map, not the repo README (#871); `tw docs search faq` finds nothing (#857) |
| Repository metadata | `gh api repos/…`, `community/profile`, GraphQL `openGraphImageUrl` | no topics, no homepage, Discussions off, Pages off, no CoC / issue forms / PR template (71% health), default social image, a stale `v0.3.0` draft release (#858, #859, #868) |
| Releases and packages | `gh release list/view`, `npm view` | v0.7.0 published 2026-12-12 with signed SHA256SUMS; v0.8.0's release run failed at `make e2e-svc` (PR #854 skips the blocked test); npm 0.7.0 for all packages |
| Docs vs code facts | a cross-check agent over versions, sizes, ports, timings, the README matrix vs COMPAT.md | README/COMPAT symbols agree 57/57; workerd pin stale in 3 docs and COMPAT's pinned-versions table 8/12 stale (#869); tarball and npm sizes don't match the artifacts (#863); the rest consistent |
| Newcomer read of the docs | an agent reading README → INSTALL → troubleshooting → upgrading → agents → demo → concepts as a Workers developer | contradictions (#864), INSTALL happy path buried (#863), README first screen (#862), FAQ gaps (#857) |
| Public hygiene | grep for personal paths, hosts, emails, "Last update", branch names, STATUS.md pointers outside status/ and changes/ | no personal paths or emails; user docs point into STATUS.md, branch names and status/ in 11 places; one `ross@example.com` (#870) |
| Positioning | workerd.dev rendered with Playwright; celld repository | Cloudflare now markets workerd as "Self-hosted Distributed Durable Objects" with `npx workerd serve` and experimental bucket clusters; celld archived 2026-12-10 and "merging our celld efforts into workerd" (#861, #867) |

Not run: anything needing a tailnet (`tw up`, `tw deploy`, the demo), the
install-test suite on fresh machines, `tw agent setup` against each coding
agent. Those stay open in #327 as maintainer items.

## Findings, ranked

1. **Positioning moved under us.** workerd.dev and the celld archive make
   the README's first sentence and `docs/alternatives.md` stale on the
   comparison every reader makes first (#867 decision, #861 docs).
2. **The README lacks a status line and a licence,** and its first screen
   is compat caveats; the GIF links to a maintainer page that needs Go
   (#862).
3. **INSTALL.md's happy path is buried** under reference material and a
   "What you need" list that doesn't match what `tw up` does; five stated
   facts are wrong (pin, sizes, root, `tw up` exits) (#863).
4. **Numbers drift with every release** because nothing tests the docs
   against the pins (#869) or anchors against headings (#860).
5. **No FAQ**; the answers exist in nine files, two are missing entirely
   (control-plane outage behaviour, Cloudflare account) (#857).
6. **The repository page isn't dressed for a landing page**: topics,
   description, Discussions, forms, CoC, social image (#858, #859, #868).
7. **A docs site is worth it** and cheap: VitePress over the existing
   `docs/*.md`, no content fork, dead links fail the build (#856; domain
   #872).
8. **Promises to re-examine before they're quoted back**: SECURITY.md's
   N−1 minor support at a days-long cadence (#865); release bodies that
   lead with "Breaking" (#866).

## Issues filed

Agent-ready: #856 docs site · #857 FAQ · #858 issue forms and PR
template · #859 repository settings · #860 broken anchors + link test ·
#861 alternatives refresh · #862 README polish · #863 INSTALL happy path ·
#864 contradictions · #869 version drift + test · #870 hygiene residue ·
#871 `tw docs show README` · #874 template READMEs · #875 template pins vs
the vendored lockfile · #876 npm package pages.

Needs decision: #865 supported versions · #866 release highlights ·
#867 README first sentence · #868 CoC contact · #872 docs-site domain.

## Tests

Docs-only branch (`sh scripts/docs-only.sh`): `make lint-docs test-docs`
(results below, per AGENTS.md).

- `sh scripts/docs-only.sh` → `docs-only: yes (1 Markdown files)`.
- `make lint-docs test-docs` → api-check, compat-check, changes-check
  (`ok, no upgrade-relevant paths changed`), check-secrets ok; `go test`
  of `./docs/...`, `./agent/...`, `./internal/catalog/...`,
  `./internal/compatdoc/...` and the doc-reference tests in `./cmd/tw/`
  all `ok`; exit 0, 22 s.
- Not run: `make lint test` and the e2e suites (nothing but this file
  changed on the branch).

## Template smoke tests (from the templates review, `tw dev`, no tailnet)

All eleven runnable templates answered their README's first request in
1.0–1.6 s with no `npm install`: hello, static-site, mcp (`--once`
initialize → `serverInfo payments`), agent, python, lock,
refund-approval, chat-agent, pi-agent, triage-desk (2 migrations, 4
seeded tickets), ai-agent (the documented `service_not_found`).
node-workflow could not run: it needs `npm install`, and the templates
on master depend on `@tailworks/node@^0.8.0`, which npm serves only after
the v0.8.0 publish (the published `create-tailworks` scaffolds `^0.7.0`).
Details and the README findings: #874, #875.
