Last update: 2026-12-12 21:30 PT. Reworked into a follow-up to #1014: amendments to ADR-011 and ADR-028 only.

# arch-adr-mgmt-replicas

## What happened

Two agents drafted the ADR for #897 in parallel, with the same slug
(`mgmt-replicas`): #1014 (branch `adr-mgmt-replicas-897`, claimed first)
and #1023 (this branch). #1014 merged, so it is the ADR:
`docs/design/adr/mgmt-replicas.md` (still a draft, listed under "Drafts"
in `docs/design/adr/README.md`). It also links the ADR from
`e2e/multimgmt/LOOP.md` and `LEDGER.md`.

When master was merged in, this branch dropped its own copy of the ADR
and took master's.

## What this branch keeps

- **ADR-011:** a dated amendment paragraph under the decision saying what
  "stateless replicas" means as built, linking
  [ADR-mgmt-replicas](../docs/design/adr/mgmt-replicas.md). The status is
  now `Amended`.
- **ADR-028:** a dated amendment paragraph:
  - §1's "inside the same SQL statement" is really a database clock that
    each replica samples every 5 s and extrapolates (`mgmt/storeclock.go`);
  - the throttle is no longer on the local clock (F7);
  - the "about 12 s" in its Consequences predates the 30 s fence.

  The status is now `Amended`.
- **README:** the 011 and 028 rows now say `Amended (2026-12-12)`.
- **The landed draft ADR:** one bullet, "Residual risks not yet tracked".
  The migration advisory lock is taken through the connection pool (H01's
  latent fragility). The bullet also points back at the admin-records
  item, which #1014 already listed. Neither risk has an issue.

## Commands and results

See the PR body for the verbatim tails of
`go test -count=1 ./docs/ -run TestADRIndex` and
`sh scripts/docs-only.sh && make lint-docs test-docs`. The branch is
docs-only, so the full `make lint test` was not run.

## Findings carried over

- The ledger names two tests that no longer exist under those names:
  `TestMM_F11b_SharedIssuer` and `TestMM_F12_SharedIDSecret`.
