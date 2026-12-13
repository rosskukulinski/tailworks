Last update: 2026-12-13. The multimgmt harness starts again a replica whose process exited on its own, instead of failing the scenario with "replica N already running" (issue #1065); a replica that crashed fails the run, and the run goes on.

# fix-mm-harness-restart-1065

Issue #1065 (bug, flaky-test): `TestMM_S2_RandomKills` failed with the single
line `chaos_test.go:561: replica 1 already running`. Replica 1, restarted
after a SIGKILL, exited at once because its Postgres proxy's dial failed
(ephemeral ports exhausted on a loaded machine). `running(1)` then reported it
down, so the quiescence loop ("every replica back up") called `start(1)`,
which refused because the dead process was still recorded: only `stop`
forgot a process (`rp.cmd = nil`), and nothing had called it.

Review of PR #1099 (first version): restarting a replica that exited on its
own with only a log line would also hide a tw-mgmt crash under chaos, which
the old harness at least failed on (by accident, as "already running"). The
second version makes a crash fail the run, and fixes `stop` for a replica
that already exited (it recorded a SIGKILL for I3 and logged "stopped").

## What changed

- `e2e/multimgmt/harness_test.go`:
  - `start(i)`: when the recorded process has exited (`rp.exited` closed),
    it is finished first (below), then a new one starts. A process that is
    still alive keeps the `Fatalf("replica N already running")`. `start`
    records where the new process's part of `rN.log` begins
    (`replica.logOff`, its `=== start` line).
  - `stop(i, sig)`: a process that has already exited on its own is only
    finished: no signal, no SIGKILL recorded in `c.kills` (which would widen
    I3's orphan window), and `rN.log` notes `=== exited (exit status 1)`
    rather than `=== stopped (killed)`. A live process is stopped as before.
  - `finish(rp, sig)` (shared; `sig` 0 = exited on its own): reads the
    process's part of the log and its exit state through `mmCrashed`. A
    crash calls `c.t.Error` with `replica N crashed (<exit state>; see
    rN.log):` and the excerpt, and the run goes on, so a scenario's
    invariants are still checked. An exit on its own that isn't a crash is
    a `t.Logf` (`replica N exited on its own (exit status 1; see rN.log)`).
    Then, as before: the log line, close the log, forget the process, drop
    idle connections, remove the socket. Every finish is checked, also those
    of processes the harness stopped (a panic during a SIGTERM shutdown
    fails the run too).
  - `cluster.onCrash`: when set, takes the crash report instead of
    `c.t.Error` (only the test of the report sets it).
- `e2e/multimgmt/replicacrash_test.go` (new, no build tag): `mmCrashed`.
  A crash is a line that starts `panic: ` or `fatal error: `, the Go
  runtime's report of a fatal signal (a line `SIGxxx: …`, such as
  `SIGSEGV: segmentation violation` or `SIGABRT: abort`; the process then
  exits 2), or death by a signal other than SIGKILL and SIGTERM (the two the
  harness sends). The excerpt is the runtime's report from its first line,
  or the last 5 lines of the log for a signal death without one: at most 16
  lines and 2 KB. `TestMMCrashed` covers it on fixture logs: a panic, a fatal
  error, the runtime's SIGABRT report, death by SIGSEGV (crashes); an error
  exit with exit status 1, SIGKILL, SIGTERM, and a panic only mentioned in
  log lines (not crashes); and the 2 KB cut of a very long line.
- `e2e/multimgmt/harness_restart_test.go` (new):
  `TestMM_HarnessRestartAfterExit`.
  1. Error exit: r0's Postgres proxy refuses every connection (`reset`, what
     a failed dial looks like to tw-mgmt), so r0 exits 1 at start. `stop`
     on it records no SIGKILL and the log notes `=== exited (exit status 1)`
     and no stop; r0 exits again on a second start; with the proxy back to
     `pass`, `start` (the quiescence step) runs it to ready.
  2. Crash: SIGABRT to the running r0 (the Go runtime reports its goroutines
     and exits 2, as on a panic; no test hook in tw-mgmt). `start` reports
     it once, with the exit state and `SIGABRT: abort` (captured through
     `onCrash`), and runs r0 to ready again.
- `e2e/multimgmt/h11_test.go`: no longer sets `c.replicas[1].cmd = nil` by
  hand after the refused join; the cleanup's `stop` finishes r1 (logged as
  an exit on its own, exit status 1).
- `LEDGER.md` is unchanged: no row's status or evidence depends on this.

## Tests

All from the repo root, Postgres as `TW_MM_PG_NAME=tw-mm-pg-1065
TW_MM_PG_PORT=55465` (OrbStack).

Second version (crash detection, `stop` on an exited replica, H11), after
merging `origin/master` at #1097:

- `go test -count=1 -run TestMMCrashed ./e2e/multimgmt/` (no tag, no
  Docker) → `ok`; all 8 fixture cases and the long-line cut pass.
- `make e2e-multimgmt MM_RUN='TestMM_HarnessRestartAfterExit|TestMM_S2_RandomKills|TestMM_H11'`
  → `ok … 119.542s`, all three PASS:
  - S2: every invariant ok (I8 0/2552), 114.4 s;
  - H11 (`TestMM_H11_FileCustodyPerReplica`): PASS, 2.9 s; its cleanup logs
    `replica 1 exited on its own (exit status 1; see r1.log)`;
  - `TestMM_HarnessRestartAfterExit`: PASS, 1.9 s. `r0.log` shows the run:
    `=== exited (exit status 1)` twice (once from `stop`, once from
    `start`), then `SIGABRT: abort` and its report, `=== exited (exit
    status 2)`, a new `=== start` and, at cleanup, `=== stopped (killed)`.
- A crash in the middle of a scenario, with a throwaway scenario (not
  committed): chaos sends SIGABRT to r1 after 5 s and leaves it down,
  `TW_MM_DURATION=20s`. The run FAILS, as it should, with
  `chaos_test.go:561: replica 1 crashed (exit status 2; see r1.log):` and the
  16-line excerpt (`SIGABRT: abort`, `PC=…`, the runtime's frames). The
  quiescence loop then starts r1 again and every invariant is still checked
  and ok (I3, I5, I6, I7, I8 0/966, I9, I11, AuditComplete, KillOnce,
  PoolExclusive, PoolTags).
- False positives: none of the 34 result directories of this branch's
  earlier runs (the full suite, including S1's SIGTERM restarts and the
  soak) has a line the classifier counts as a crash.
- `make lint` → exit 0 (26 s, waited for a load under 16).
- `make test` → exit 0 (4 min 20 s).

First version (the restart fix):

- New check on the old harness (`harness_test.go` from `origin/master`):
  `make e2e-multimgmt MM_RUN=TestMM_HarnessRestartAfterExit` →
  `harness_restart_test.go:37: replica 0 already running`, FAIL (7.7 s).
  With the fix → PASS (8.0 s).
- The quiescence loop, with a throwaway scenario (not committed): chaos
  SIGKILLs r1, restarts it with its proxy on `reset` so it exits on its own,
  then sets `pass` and leaves r1 down, `TW_MM_DURATION=20s`. Old harness:
  `chaos_test.go:561: replica 1 already running`, FAIL (the #1065 failure,
  line for line). Fixed harness: r1 restarted, every invariant ok, PASS
  (43.5 s).
- `sh scripts/check-changes.sh` → `ok (no upgrade-relevant paths changed)`:
  no release note.
- `make lint` → exit 0 and `make test` → exit 0 after each `origin/master`
  merge (the first `make test`, at a load average above 30, failed only
  `hostd` `TestFenceClosesOpenWebSockets`, the load-sensitive test of #653
  and #799; the rerun passed whole).
- `make e2e-multimgmt` (seed 1, the full suite) → `ok … e2e/multimgmt
  1398.202s`, 27 top-level tests passed, none failed: the 12 scenarios
  (S1–S6, S7a, S8–S12), the soak, the 12 H regressions, `TestMMI3Check` and
  `TestMM_HarnessRestartAfterExit`. The full suite was not rerun for the
  second version; the set above was.

## Notes

- Not run by `make lint`: staticcheck with `-tags e2emultimgmt`. On this
  package it reports two findings that predate this branch
  (`chaos_test.go` `callAnyTrace` returns its error before the trace, ST1008;
  `harness_test.go` `setecDelete` is unused, U1000); none in the new code.
  The untagged files (`replicacrash_test.go`, `i3oracle_test.go`) are
  checked by `make lint`'s staticcheck.
- `make test` does not run `./e2e/multimgmt` (its list has no `./e2e/...`),
  so `TestMMCrashed` and `TestMMI3Check` run in `make e2e-multimgmt` (and
  with `go test ./e2e/multimgmt/`). `i3oracle_test.go`'s comment says
  `make test` runs its unit test; it doesn't.
