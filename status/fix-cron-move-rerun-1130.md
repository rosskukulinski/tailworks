Last update: 2026-12-17 20:30 PT. Planned moves hand the old host's cron minute over (#1130); unplanned takeovers documented as at least once.

# fix-cron-move-rerun-1130

Issue #1130 (maintainer decision: options 1 and 3). Ledger:
`e2e/dataplane/ledger/cron-alarms.md` C-F5 (and the C-F4 amendment).

## What changed

- **mgmt** (`mgmt/cronhandover.go`, one call in `Deploy`'s move branch in
  `mgmt/service.go`): just before `MoveLease` on a planned move
  (`--replace`, so drains too), if the new bundle has cron triggers, mgmt
  pushes `POST /v1/push/cron-handover {tenantID, workload, epoch}` to the
  old host, bounded by `PushTimeout` (2 s), and stores the answer in
  `workload_cron_last` (`recordCronLast`, same checks as a heartbeat). The
  new host's assignment carries it as before (#600). If the push fails
  (old host unreachable, old hostd 404), the move goes ahead as before. If
  `MoveLease` fails after a handover, mgmt sends `release: true`.
  `pushJSON` now also serves an embedded (in-process) host.
- **hostd** (`hostd/cronhandover.go`, one route in `http.go`, two fields on
  `workload`, one check in `cronDue`): the handler answers the workload's
  `cronLast` and deployment ID and holds the workload's triggers from that
  moment: while its epoch is ≤ the handed-over epoch, until a release, or
  for at most `max(FenceAfter, 30 s)` (by then the host has either synced
  its assignments or stopped trusting its lease). The hold also closes the
  window where a stateless old copy ran a minute between `MoveLease` and
  its next sync.
- **e2e checker**: C1's `knownRerun` excuses a rerun across hosts only
  after an unplanned fault (kill, stop, cut; not `move`, `redeploy`,
  `reschedule`) on the first host within 5 s of the run, with or without a
  clock step. `TestCronCheckers`: 4 new cases (the 12-15 shape fails C1;
  planned move + clock step fails; unplanned takeover without a step is
  excused; unplanned takeover long after the run fails).
- **e2e harness fix** (`testdata/cron/stateful/src/index.js`): a chain's
  `alarm()` stopped overwriting a chain `arm()` started while its fire
  report was in flight. Seen on this branch as an A1 failure in cron
  20261215 (two "never fired" alarms during a `reschedule`, chains
  `cb3d80b9`/`13b4e4b2` on one object); unrelated to the move fix.
- Docs: `docs/cron-triggers.md` "Across a move", `docs/contracts/hostd-api.md`,
  `security/THREAT-MODEL.md` (the push needs an epoch), `e2e/dataplane/LOOP.md`
  C1, `changes/fix-cron-move-rerun-1130.md`.

## Tests

| Command | Result |
|---|---|
| `go test ./hostd -run TestCron` | pass (`TestCronHandoverOnMove`, `TestCronHandoverReleased` new) |
| `go test ./mgmt -run 'TestCronHandover\|TestCronLast\|TestStoreCronLast'` | pass (`TestCronHandoverOnMove`, `TestCronHandoverFallback`, `TestCronHandoverReleasedOnFailedMove` new); `TestCronHandoverOnMove` fails with the handover call disabled |
| `go test -tags e2edataplane -run TestCronCheckers ./e2e/dataplane/` | pass |
| `make lint` | pass |
| `TW_DP_SEED=20261215 make e2e-dataplane-cron` (first run, before the harness fix) | cron: C1 pass; A1 failed (the harness race above, no move in that run); alarms not reached |
| `TW_DP_SEED=20261215 make e2e-dataplane-cron` (after) | pass, cron and alarms; alarms had 3 moves, C1 0 reruns |
| `TW_DP_SEED=20261217 make e2e-dataplane-cron` | pass, cron (2 moves) and alarms (1 move) |
| `TW_DP_SEED=31 make e2e-dataplane-cron` | pass, cron and alarms (1 move) |
| `make e2e-placement` | pass |
| `make e2e-multimgmt` (local OrbStack) | pass, 41 subtests |
| `make test` (before merging master) | 3 runs, each with one different unrelated timing failure under load: `mgmt:TestContainerPlacement` (host not live in 10 s), `hostd:TestRealMgmtStores/Queues/SlowHeartbeatReleasesBatch`, `hostd:TestPublicHTTPSRequired` (passes `-race -count=3` alone) |
| `make lint test` after merging origin/master (393abbe7) | pass |

Not run: `make test-pg` (no store or migration change; `recordCronLast`
reuses `AdvanceCronLast`).

## Residual risk

- A planned move whose old host doesn't answer within 2 s (or runs an
  older hostd) falls back to the heartbeat's minute: the old gap.
- A move that fails after the handover and whose release push is lost
  holds the old host's triggers for up to 30 s; a minute boundary in that
  window is skipped (no catch-up).
- Unplanned takeovers stay at least once within a heartbeat of a run
  (documented; C1 notes them).
