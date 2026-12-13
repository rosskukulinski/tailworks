Last update: 2026-12-12 20:40 PT. ADR-mgmt-replicas drafted (issue #897); docs-only checks green.

# arch-adr-mgmt-replicas

## What was written

- `docs/design/adr/mgmt-replicas.md` (`ADR-mgmt-replicas`, draft, no number
  claimed; AGENTS.md rule 5). Status "Accepted (2026-12-12), recording
  what is built". It records the shipped multi-replica design of tw-mgmt:
  1. the shared store is the only coordination channel (no leader, no
     gossip; in-memory state is cache);
  2. one clock, the store's (`dbClock` samples and extrapolates);
  3. skew reported, not gated;
  4. leases with epochs as one conditional write, epoch as fencing token;
  5. one winner per contended action (mint claim, warm-key take, throttle
     row, quota/budget in the insert transaction, idempotent create, kill,
     device-delete claim lease, `secret_choice`, per-workload advisory lock);
  6. intents commit with the change (audit outbox, device-delete intent);
  7. every replica runs the background work; one-replica work takes a store
     lease (`warmpool/…`, `upgrade/…`);
  8. replica registry and the shared-custody refusal;
  9. store-loss behaviour (503, bounded pool, `svc:tw-mgmt` gate).
  Plus the invariants I3–I9 with their tests, a failure-mode list,
  alternatives (single leader, per-replica stores, consensus layer, S3
  leases, refusing on skew, audit options a/c, doing nothing) and residual
  risks with issues (#909, #899, #902, #898, #903, #904). 307 lines.
- Amendment paragraphs (dated 2026-12-12, original text kept, status now
  `Amended`, README rows updated to match):
  - ADR-011: what "stateless replicas" means as built.
  - ADR-028: §1's "same SQL statement" is a sampled-and-extrapolated
    clock; the throttle is no longer on the local clock; the "about 12 s"
    in its Consequences predates the 30 s fence.
- No README row for the draft (the lead adds it with the number). ADR-041
  and ADR-060 needed no change: neither says anything this ADR amends.

## Sources consolidated

`e2e/multimgmt/LEDGER.md` (F1–F22, H01–H24, S1–S11, the FINAL block),
`e2e/multimgmt/LOOP.md` (invariants), ADR-011, ADR-028 (incl. the timing
table from #900), ADR-041 §7–8, `security/audit-2026-12/architecture.md`
§3 rows A4–A15, §4.2, §7.2, `docs/postgres.md`, and the code:
`mgmt/storeclock.go`, `mgmt/replicas.go`, `mgmt/timing.go`,
`mgmt/auditoutbox.go`, `mgmt/sqlstore.go` (leases, `ClaimMint`,
`UpdateThrottle`, `ClaimDeviceDelete`, `ChooseSecret`, `migrate`),
`mgmt/warmkeys.go`, `mgmt/upgrades.go`, `mgmt/dofailover.go`,
`mgmt/svcgate.go`, `mgmt/service.go` (`Start`, `now`, `Reap`). Every test
name cited was checked with `git grep "func <name>("`.

## Commands and results

```
$ go test -count=1 ./docs/ -run TestADRIndex -v
--- PASS: TestADRIndex (0.00s)
PASS
ok  	github.com/rosskukulinski/tailworks/docs	0.062s

$ sh scripts/docs-only.sh
docs-only: yes (4 Markdown files)

$ make lint-docs test-docs     # exit 0
check-secrets: ok
ok  	github.com/rosskukulinski/tailworks/docs	0.356s
ok  	github.com/rosskukulinski/tailworks/internal/compatdoc	2.064s
ok  	github.com/rosskukulinski/tailworks/cmd/tw	0.766s
```

Full `make lint test` not run: the branch is docs-only.

## Left out, and findings

- **`e2e/multimgmt/LOOP.md` and the LEDGER F-rows don't link the ADR yet.**
  The issue's done-when asks for it, but a change under `e2e/` makes the
  branch non-docs-only (`scripts/docs-only.sh`), and the link has to be
  rewritten when the number is assigned anyway. Add it in the numbering
  change.
- The ledger names two tests that no longer exist under those names:
  `TestMM_F11b_SharedIssuer`, `TestMM_F12_SharedIDSecret`. The ADR cites
  `TestMM_H13_OBORootKeyDiverges`, `TestMM_F11_OBORootChosenOnce` and
  `TestMM_F12_IdentityConflictStillRefused` instead.
- Two residual risks have no issue: admin audit records (tenant, host,
  undeploy, purge, …) are not yet atomic with their change (F22
  follow-up), and the migration advisory lock is taken through the
  connection pool (H01's latent fragility; `mgmt/sqlstore.go` `migrate`).
  The ADR says so; filing them is the maintainer's call.
- Another comment on #897 (branch `adr-mgmt-replicas-897`) predates this
  branch by minutes; no such branch exists on origin.
