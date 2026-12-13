Last update: 2026-12-13. The multimgmt harness starts again a replica whose process exited on its own, instead of failing the scenario with "replica N already running" (issue #1065).

# fix-mm-harness-restart-1065

Issue #1065 (bug, flaky-test): `TestMM_S2_RandomKills` failed with the single
line `chaos_test.go:561: replica 1 already running`. Replica 1, restarted
after a SIGKILL, exited at once because its Postgres proxy's dial failed
(ephemeral ports exhausted on a loaded machine). `running(1)` then reported it
down, so the quiescence loop ("every replica back up") called `start(1)`,
which refused because the dead process was still recorded: only `stop`
forgot a process (`rp.cmd = nil`), and nothing had called it.

## What changed

- `e2e/multimgmt/harness_test.go`:
  - `finish(rp, how)`: the tail `stop` had (note how the process ended in
    `rN.log`, close the log, forget the process, drop the client's idle
    connections, remove the socket), now shared.
  - `start(i)`: when the recorded process has exited (`rp.exited` closed), it
    logs `replica N exited on its own (exit status 1; see rN.log); starting
    it again`, finishes the process with `=== exited (exit status 1)` in the
    replica log, and starts a new one. A process that is still alive keeps
    the `Fatalf("replica N already running")`. It also reads `rp.cmd` under
    `repMu` now, as `running` does.
  - `stop`: unchanged behaviour; its tail is `finish`, so its log line is
    still `=== stopped (killed) <time>`.
- `e2e/multimgmt/harness_restart_test.go` (new):
  `TestMM_HarnessRestartAfterExit`. r0's Postgres proxy refuses every
  connection (`reset`, what a failed dial looks like to tw-mgmt), so r0 exits
  at start; the test waits for `exited` (60 s bound), checks `running(0)` is
  false, puts the proxy back to `pass`, calls `start(0)` (the quiescence
  step) and waits for r0 to be ready (60 s), then checks `r0.log` notes the
  exit before the second start.
- `LEDGER.md` is unchanged: no row's status or evidence depends on this.

## Tests

All from the repo root, Postgres as `TW_MM_PG_NAME=tw-mm-pg-1065
TW_MM_PG_PORT=55465` (OrbStack).

- New check on the old harness (`harness_test.go` from `origin/master`):
  `make e2e-multimgmt MM_RUN=TestMM_HarnessRestartAfterExit` →
  `harness_restart_test.go:37: replica 0 already running`, FAIL (7.7 s).
- Same with the fix → PASS (8.0 s); the test log shows
  `replica 0 exited on its own (exit status 1; see r0.log); starting it again`,
  and `r0.log` has tw-mgmt's `store: failed to connect … connection reset by
  peer`, `=== exited (exit status 1)`, then the second `=== start` and a
  served socket.
- The quiescence loop itself, with a throwaway scenario (not committed):
  `runScenario` whose chaos SIGKILLs r1, restarts it with its proxy on
  `reset` so it exits on its own, then sets `pass` and leaves r1 down.
  `TW_MM_DURATION=20s`:
  - old harness: `chaos_test.go:561: replica 1 already running`, FAIL
    (the #1065 failure, line for line);
  - fixed harness: `chaos_test.go:561: replica 1 exited on its own (exit
    status 1; see r1.log); starting it again`, then every invariant ok
    (I3, I5, I6, I7, I8 0/1016, I9, I11, AuditComplete, KillOnce,
    PoolExclusive, PoolTags), PASS (43.5 s).
- `sh scripts/check-changes.sh` → `ok (no upgrade-relevant paths changed)`:
  no release note.
