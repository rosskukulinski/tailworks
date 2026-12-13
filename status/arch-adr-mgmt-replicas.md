Last update: 2026-12-13 PT. Numbered ADR-068 (mgmt replicas) and amended ADR-011 and ADR-028 (#897 follow-up).

# arch-adr-mgmt-replicas

## What happened

Two agents drafted the ADR for #897 in parallel, both under the slug
`mgmt-replicas`: #1014 (branch `adr-mgmt-replicas-897`, claimed first) and
#1023 (this branch). #1014 merged to master as an unnumbered draft.
Merging master into this branch dropped this branch's copy of the ADR and
kept #1014's text. The branch then took over the numbering change.

## What this branch changes

- **Numbering** (AGENTS.md rule 5). `docs/design/adr/mgmt-replicas.md`
  becomes [`068-mgmt-replicas.md`](../docs/design/adr/068-mgmt-replicas.md)
  with the title `# ADR-068:`. Before taking 068 I checked that no file on
  master and no open PR uses it. The status is now "Accepted 2026-12-13
  (issue #897). Built: …". README gets a 068 row ("Accepted"), and the
  Drafts entry and its heading are gone. Every link and mention of
  `ADR-mgmt-replicas` now points at ADR-068: README,
  `e2e/multimgmt/LOOP.md`, `e2e/multimgmt/LEDGER.md`, ADR-011 and
  ADR-028. Two places keep the old slug as history:
  `security/audit-2026-12/architecture.md` (the issue draft) and
  `status/adr-mgmt-replicas-897.md` (another branch's status file).
- **ADR-068:** one new bullet, "Residual risks not yet tracked". The
  migration advisory lock is taken through the connection pool (H01's
  latent fragility). The bullet also points back at the admin-records
  item #1014 already listed. Neither risk has an issue.
- **ADR-011:** a dated amendment paragraph under the decision saying what
  "stateless replicas" means as built. The status is now `Amended`.
- **ADR-028:** a dated amendment paragraph:
  - §1's "inside the same SQL statement" is really a database clock that
    each replica samples every 5 s and extrapolates (`mgmt/storeclock.go`);
  - the throttle is no longer on the local clock (F7);
  - the "about 12 s" in its Consequences predates the 30 s fence.

  The status is now `Amended`.
- **README:** the 011 and 028 rows now say `Amended (2026-12-12)`.

## Commands and results

The PR body has the verbatim tails of these commands:

- `go test -count=1 ./docs/ -run TestADRIndex`
- `make lint-docs test-docs`
- `make lint`

The branch is not docs-only, because the e2e/multimgmt Markdown files
changed. CI runs the full suite.

## Findings carried over

- The ledger names two tests that no longer exist under those names:
  `TestMM_F11b_SharedIssuer` and `TestMM_F12_SharedIDSecret`.
