# Cron triggers and DO alarms: ledger

Issue #419. Process: `../LOOP.md`, section "Cron triggers and alarms".
Scenarios `cron` and `alarms` (`TW_DP_SCENARIO`, `make
e2e-dataplane-cron`). Findings are filed as GitHub issues labelled
`dataplane-chaos`.

## Status

| Scenario | Clean seeds (consecutive) | Notes |
|---|---|---|
| cron | With the clock faults: 33, 35 (macOS); 34 (Linux arm64). Before them: 4, 7 (macOS); 11, 13 (Linux) | C2 notes a stateless overlap across a takeover (documented, #566) instead of failing on it (C1 noted #594 until #605 merged, and #600 until cron-last-600). C1 notes a rerun after an unplanned takeover within a heartbeat of the run (at least once, C-F4/C-F5) |
| alarms | 3, 5, 6 (macOS); 12 (Linux arm64) | |

Done when (#419): 3 clean seeds per scenario: met. Nightly runs both
(`e2e-dataplane-cron`).

Clock steps: `clock-back` and `clock-forward` (on the #564 hook) are in
the `cron` scenario since 2026-11-25. Every host follows one offset file
(the harness gives every process the same environment), and only hostd's
clock moves, which decides when cron is due. Not covered: hosts whose
clocks *differ*.

## Findings

| ID | Verdict | Invariant | Issue | Summary |
|---|---|---|---|---|
| C-F1 | CONFIRMED, DOCUMENTED (#566, option 2) | C2 (no overlap) | #566 | A **stateless** workload's cron run in flight on a host that is cut off from mgmt (or stalled) past the lease goes on after the takeover, beside the new host's next run of that trigger. `cronLeaseFresh` (`hostd/cron.go`) only stops a stale host *starting* runs, and nothing fences a stateless workload. Seen 4 times in each of 2 runs of cron seed 2, 1 in cron 4, 3 in alarms 5 (macOS), 3 in alarms 12 (Linux). The stateful workload had no overlap once #556 was in. The fix traded long jobs surviving a mgmt outage against no-overlap across hosts. Decision: keep long jobs; `docs/cron-triggers.md` documents that no-overlap holds per host ("Across a takeover"). C2 keeps these as notes |
| C-F3 | FIXED (#605) | C1 (once per minute) | #594 | A hostd restart while the clock is stepped back (or after it ran future minutes while fast) reruns minutes that already ran: `cronLast` lived in memory only. cron 31: 4 pairs, cron 32: 4 pairs, all on one host with hostd restarted inside a `clock-back`. The fix keeps it in `<DataDir>/cron-last.json`, with deterministic test `hostd:TestCronLastSurvivesRestart`. C1 fails on these again since #605 merged |
| C-F4 | FIXED (branch cron-last-600) | C1 (once per minute) | #600 | After a move, a host whose clock is behind (here, a step back 11 s after a `move`) reruns a minute the old host ran: `cronLast` was per host. cron 32: 4 pairs (h1, then h3). The fix: hostd reports `cronLast` in its heartbeat, mgmt keeps the latest per workload (`workload_cron_last`) and the new host's assignment carries it; deterministic tests `hostd:TestCronSeedAfterMove`, `mgmt:TestCronLastHandedToNewHost`. C1 fails on these again, except a run its host had no heartbeat to report (a fault within 5 s of the run). Since #1130 (C-F5) only an unplanned takeover is excused that way: a planned move hands the minute over itself. At least once for an unplanned takeover within a heartbeat of a run is the documented behaviour (`docs/cron-triggers.md` "Across a move") |
| C-F5 | FIXED (branch fix-cron-move-rerun-1130) | C1 (once per minute) | #1130 | A planned `move` landing within a heartbeat after the old host ran a minute reruns it on the new host, with no clock step: the old host's next heartbeat, which would have carried `cronLast` (C-F4), came after the move. Nightly 2026-12-15, alarms 20261215: 3 pairs (`* * * * *`, `0-59 * * * *`, `*/1 * * * *`), h2 at 08:45:00.07, then h1 (epoch 3) at 08:45:02.35, move 08:44:56–08:45:02. The fix (maintainer decision on #1130, options 1 and 3): just before a planned move or drain moves the lease, mgmt asks the old host for the workload's last minute (`POST /v1/push/cron-handover`, `mgmt/cronhandover.go`, `hostd/cronhandover.go`), stores it in `workload_cron_last`, and the old host runs none of the workload's triggers after it answers. Only bundles with crons pay the round trip; an old host that doesn't answer within `PushTimeout` leaves the move as before. Deterministic tests `hostd:TestCronHandoverOnMove`, `TestCronHandoverReleased`, `mgmt:TestCronHandoverOnMove`, `TestCronHandoverFallback`, `TestCronHandoverReleasedOnFailedMove`. C1 now fails a rerun across a planned move (`move`, `redeploy`, `reschedule`) with or without a clock step, and notes one after an unplanned takeover (a kill, stop or cut of the first host within 5 s of the run), with or without a clock step |
| C-F2 | CONFIRMED, FIXED by #556 | A1, C2 (stale side effects) | #501 | Before #556, a host stalled past the lease and resumed after the takeover made alarm and cron egress calls after the new copy's first: 24 stale alarm fires (cron 2) and 18 (alarms 3, all after `pause-hostd-takeover`), and one stateful cron run still reporting 6 s after the new host's run began. That's F3 (#501), seen here on macOS, where the dp loop never saw it. With #556 merged, the same seeds give 0 stale fires and 0 stateful overlaps |

## Harness notes (not product bugs)

- The stale-host check excused the old host for a `move`'s 5 s but
  flagged the *new* host's first alarms, which can come before the watcher
  sees the deployment active. It now accepts any host the workload was
  seen on in [t − slack, t + 3 s]. `TestCronCheckers` covers it.
- An alarm `set` made by a stale copy (after the move) can never fire
  (that storage is gone). It's counted under stale fires, not "never fired".
- The workload's reports to the recorder are lossy if egress fails: a
  `crash-hostd` right as an alarm came due lost that alarm's `fire` report,
  though the alarm ran (seq 11 followed): cron 4's first run, 2 "never
  fired". `alarm()` now throws when the `fire` report doesn't get through,
  so workerd retries it.

## Run log

| Run (results dir) | Scenario / seed | Verdict |
|---|---|---|
| 20261125T062341Z-cron-1 | cron 1, 90 s smoke, `reschedule,kill-workerd` | pass. 10 schedule changes |
| 20261125T062743Z-cron-2 | cron 2 (before #556) | C2: 4 stateless overlaps (C-F1) and 1 stateful one, A1: 24 stale fires (C-F2) |
| 20261125T062743Z-alarms-3 | alarms 3 (before #556) | A1: 18 stale fires after `pause-hostd-takeover` (C-F2), 2 "never fired" (a checker gap, fixed) |
| 20261125T063630Z-cron-2 | cron 2, merged with #556 | pass on replay with the #566 note (4 known overlaps). 0 stale fires |
| 20261125T063650Z-alarms-3 | alarms 3, merged with #556 | pass |
| 20261125T064540Z-cron-4 | cron 4 | A1: 2 "never fired": HARNESS (a lost report, fixed). 1 known #566 overlap |
| 20261125T064555Z-alarms-5 | alarms 5 | pass. 3 known #566 overlaps |
| Linux arm64 (Lima), cron 11 | cron 11 | pass. 3 stalled-host takeovers |
| Linux arm64 (Lima), alarms 12 | alarms 12 | pass. 3 known #566 overlaps |
| 20261125T065400Z-cron-4 | cron 4, after the report fix | pass. 2 schedule changes, 1 known #566 overlap |
| 20261125T065415Z-alarms-6 | alarms 6 | pass. 4 stalled-host takeovers |
| 20261125T070230Z-cron-7 | cron 7 | pass. 16 faults, 4 schedule changes. 18 of 40 due minutes skipped, each with the host down, stalled or taken over across that boundary |
| Linux arm64 (Lima), cron 13 | cron 13 | pass. 2 stalled-host takeovers, a cut-takeover, a move, 2 schedule changes |
| 20261125T073422Z-cron-31 | cron 31, `clock-back,clock-forward`, 5m | C1: 4 reruns after hostd restarted under `clock-back` (C-F3, #594). Passes on replay with the note |
| 20261125T074354Z-cron-32 | cron 32 | C1: 4 reruns across a `move` followed by a `clock-back` (C-F4, #600), and 4 more (#594). Passes on replay with the notes |
| 20261125T074408Z-cron-33 | cron 33 | HARNESS: the build failed (the checkout switched branches during it). Rerun below |
| 20261125T075309Z-cron-33 | cron 33 | pass |
| 20261125T075324Z-cron-35 | cron 35 | pass. `clock-forward` +2m24s with a hostd restart, 2 schedule changes, 2 known #566 overlaps |
| Linux arm64 (Lima), cron 34 | cron 34 | pass. `clock-back` −1m49s with a hostd restart |
| 20261125T080709Z-cron-31 (#605 merged in locally) | cron 31, `clock-back,clock-forward`, 5m | pass, **0 reruns** (4 without the fix): #594 fixed |
| 20261125T083221Z-cron-36 | cron 36, 3m, on master with #603 and #588 merged in | pass. 2 `clock-back`, one with a hostd restart |
| 20261218T031646Z-cron-20261215 (branch fix-cron-move-rerun-1130) | cron 20261215 | C1 pass. A1: 2 "never fired": HARNESS, an `arm()` during a `reschedule` raced a running `alarm()` on the same object, which then overwrote the new chain's seq and alarm (fixed in `testdata/cron/stateful`) |
| 20261218T032423Z-cron-20261217, 20261218T033121Z-alarms-20261217 (branch fix-cron-move-rerun-1130) | cron, alarms 20261217 | pass. 3 `move`s, each with a cron handover; C1 0 reruns |
| 20261218T033822Z-cron-31, 20261218T034522Z-alarms-31 (branch fix-cron-move-rerun-1130) | cron, alarms 31 | pass. 1 `move` with a handover |
| 20261218T035238Z-cron-20261215, 20261218T040221Z-alarms-20261215, after the harness fix (branch fix-cron-move-rerun-1130) | cron, alarms 20261215 (the 12-15 nightly's seed) | pass. alarms: 3 `move`s, C1 0 reruns (C-F5 fixed) |
