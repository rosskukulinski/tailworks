# adr-mgmt-replicas-897

Last update: 2026-12-12 PT. Draft ADR-mgmt-replicas for mgmt replicas and
store consistency (issue #897).

## What changed

- `docs/design/adr/mgmt-replicas.md`: new draft ADR (`ADR-mgmt-replicas`,
  Proposed, no number per AGENTS.md rule 5). It states the model the
  multi-replica loop's fixes F1–F22 add up to: the store as the only
  coordination channel, the store clock, conditional writes for races,
  intents committed in the change's transaction (audit outbox, device
  deletes), store leases for background work that must not run twice, the
  replica registry, and fail-static on store outages. It takes LOOP.md's
  I3–I9 as its invariants, each with its tests; lists what is deliberately
  not provided (no leader, no gossip, skew reported not gated, no store
  replication); and states the amendments ADR-011 and ADR-028 get when it is
  numbered.
- `docs/design/adr/README.md`: a "Drafts" list under the index table with
  the draft (a table row needs a number, which `TestADRIndex` checks).
- `e2e/multimgmt/LOOP.md`: points at the ADR in the intro and above the
  invariants table.
- `e2e/multimgmt/LEDGER.md`: a pointer to the ADR above the F-rows (fix
  queue) and at the top of Findings (F15–F22).

Finding while writing it: ADR-028 §2 still lists throttles and the WIF
issuer as local-clock uses. The shared throttle is store-timed
(`storeTimedClock`, F7) and the WIF issuer was removed by ADR-042; the ADR
records this as an amendment to apply when it is numbered.

## Tests

- `go test ./docs/ -run TestADRIndex -count=1 -v`: PASS.
- `make lint-docs`: the steps up to `check-changes` passed ("no
  upgrade-relevant paths changed", so no `changes/` fragment);
  `compat-upstream-check` failed to link with "no space left on device".
- `make test-docs`: build failed with "no space left on device" in
  `./cmd/tw` (the machine's data volume was at 100 %, about 200 MB free,
  shared with other agents).
- `make lint test`: not run locally for the same reason. The branch is not
  docs-only by `scripts/docs-only.sh` (it touches `.md` files under
  `e2e/`), so CI runs the full gates.

## Next

- Number the ADR at merge to master, apply the ADR-011/028 amendments then,
  and replace `ADR-mgmt-replicas` everywhere (`git grep ADR-mgmt-replicas`).
  The draft is dated 2026-12-12; `TestADRIndex` fails a draft older than
  14 days.
