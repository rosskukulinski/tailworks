# arch-adr-records

Last update: 2026-12-12 19:20 PT. ADR records brought up to date: stale statuses
(#908), amendments to the early ADRs (#919), a template and a stricter
index check with ADR-060 split and the tailnet-https draft numbered (#920),
and six backfilled ADRs for shipped decisions that had none (#918).

## What changed

- **Statuses and amendments (#908, #919).** 004 Withdrawn; 010 Deferred,
  not built; 013, 021, 026 Superseded in part by ADR-042; 018 Superseded by
  ADR-064; 007, 009, 012, 020 Amended. Each carries a dated
  `**Amendment (2026-12-12, …):**` paragraph under its decision saying what
  changed and which ADR or issue did it; the original text stays. ADR-005
  has an "As built" paragraph (netd as a library, shared fate, #896);
  ADR-023 says it amends ADR-007; ADR-041 no longer calls the SQLite →
  Postgres store copy "not built" (`mgmt/storecopy.go`); ADR-060's status
  says built (2026-12-11, step 3a dropped). The RFC's table is "As built
  (master, 2026-12)" with a checked-on date and its anchor updated; RFC §13
  is a "Known unknowns" list (each item says what would answer it; answered
  and moot items marked).
- **Template and check (#920).** `docs/design/adr/TEMPLATE.md` (Context,
  Decision, Alternatives considered, Consequences and residual risks; the
  status vocabulary Proposed / Accepted / Amended / Superseded / Deferred /
  Withdrawn / Rejected). `TestADRIndex` now checks every ADR for a Date, a
  status from the vocabulary (file and index row) and the core sections;
  ADRs dated 2026-12-12 or later also need Alternatives considered, a status
  that says what is built, and ≤ 400 lines; a draft older than 14 days by
  its Date line fails. The ADRs it flagged got minimal additions: Context
  for 002, 003, 006, 015, 019, 020, 022, 024, 054, 056; Decision for 002,
  003, 019, 031; Consequences for 002, 003, 004, 009, 010, 011, 012, 013,
  014, 015, 018, 019, 020, 022, 024, 025, 026, 030, 031, 056; 028's status
  leads with its vocabulary word. ADR-060 keeps the decision (Option I,
  REC.n, Q.n, V.n, §5, §6) and its §1, §3, options A–H and §7 moved
  verbatim to `docs/design/notes/platform-stores-off-mgmt.md` with the
  original section numbers and claim IDs. `tailnet-https.md` (shipped in
  0.6.0, PR #402) is ADR-061; the two Go comments naming the slug now say
  ADR-061.
- **Backfilled ADRs (#918):** 062 Node runtime on the host, 063 netd in
  tw-hostd, 064 custody default (supersedes 018), 065 locks, 066 cron
  triggers, 067 the workload as the unit of isolation. Each records what is
  built, cites the code and tests, and links the open decision it touches
  without deciding it.
- README.md index: intro (template, vocabulary, what the test checks),
  updated rows, seven new rows. AGENTS.md rule 5: start from TEMPLATE.md;
  the 14-day draft rule.

## Tests

- `go test -count=1 ./docs/ -run TestADRIndex`: ok (first run flagged 006,
  025, 030, 031 and 065's status; fixed as above, then ok).
- `make test-docs`: ok (`docs`, `agent`, `internal/catalog`,
  `internal/compatdoc`; `cmd/tw` CLIReference, DesignDocs,
  DocsNameRealCommands, DocRefCheck, DocPolicySnippets, Skill).
- `make lint`: ok (api-check, compat-check, changes-check, gofmt, go vet
  including the tagged e2e packages, check-secrets).
- `sh scripts/docs-only.sh`: no (`docs/design_test.go`,
  `hostd/tailnethttps.go`, `netd/tailnethttps.go`), so CI runs the full
  `make lint test`. Not run locally: other branches were building on this
  machine, per the lead's instruction.
- `make changes-check` (in lint): no fragment needed; no upgrade-relevant
  path changed.

## Deliberately not recorded

The four `needs-decision` questions are linked, not decided: the default
tier (#913, from ADR-007 and ADR-067), the egress policy (#914, from
ADR-019), journaled D1's Q.15 (#915, from ADR-060), the `tailscale.com`
pin (#917, from ADR-004). ADR-044 and ADR-038's decision lines are left for
#915.

## Left out, and why

- #920 asked the test to fail on a draft "older than 14 days without an open
  PR naming it". A Go test can't see GitHub, so it fails on the draft's
  Date line being older than 14 days; a draft is re-dated when revised, and
  a PR build is by definition the open PR. Documented in TEMPLATE.md and
  README.md.
- #908 offered "issues or a Known unknowns list" for RFC §13; the list was
  chosen (no issues filed).
