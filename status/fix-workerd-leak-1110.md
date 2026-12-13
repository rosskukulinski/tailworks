Last update: 2026-12-13 PT. #1110: hostd's Close stops the instances a deploy or restart is still starting, and waits for every child; devreap's watchdog reaps removed dirs; hostd test envs fail a test that leaves a workerd behind.

# fix-workerd-leak-1110

Issue #1110: test runs left `workerd serve` processes reparented to launchd
(PPID 1), their dirs (`/tmp/tw-hd-*`, `/tmp/tw-sp-*`) already gone. On this
machine, 65 of them from other worktrees when this branch started: 35 under
a hostd env's `run-h2` (a move target), 15 under an env's `run`, 15 under
`TestCLISingleProcess`'s `tw-sp-` state dir (`run/h/i1-…`, `run/h/i2-…`).

## Root cause

Reproduced on master (9007d856) with `go test -race -count=50 -run
'^TestFenceClosesOpenWebSockets$' ./hostd/` (load 13 rising to 25): 6
workerds left with PPID 1, every one `…/run-h2/i1-…/config.capnp`, h2's
first instance. A run with temporary log lines in `deploy` and `Close`
(30 runs, one leak) showed the order:

```
14:00:01.272 h2 deploy: startInstance begins (spawn workerd, wait for its health check)
14:00:01.296 h2 Close: workload wsfence status=starting active=false   (stopAll: nothing to stop)
14:00:01.318 h2 deploy: startInstance returns, the deploy switches to it   (pid 65954)
14:00:01.353 h2 Close returned
```

The leaked pid was 65954. `Host.Close` stopped each workload's *active*
instance (`w.stopAll`) and nothing else. A deploy's instance becomes active
only after `startInstance` has spawned workerd and seen its health check
and the deploy has switched to it, and `startInstance` doesn't watch the
host's context. So a Close during that window missed it, the deploy then
switched to it on the closed host, and nothing ever stopped it. The test
ended right after h1's fence; h2's deploy of the moved workload was still
starting. The env then removed its dir, and at exit devreap's watchdog
found no owner file in it and killed nothing (gap 2 of the issue).

Two more ways a child outlived Close, found reading the same paths:

- **A restart racing stop().** `onExit` checks `stopping`, then `spawn`
  starts the new workerd and only then publishes it in `inst.cmd`. A
  `stop()` in between read the old (exited) cmd, so the new one ran on.
- **A second stop() returned at once.** `stop()` was a CAS on `stopping`:
  the second caller (Close, while an undeploy's `stop()` still waited up to
  3 s for workerd to exit after SIGTERM) returned immediately, and Close
  could return with the child still running. If the test binary exited
  within those 3 s, nothing killed it. That can explain leaks under an
  env's own `run` dir (for example h1's fenced copy, still draining its
  WebSocket when the test ended); I didn't catch one of those in the act.

`childreap.go`'s ledger had the same window: a child an in-flight deploy
started after Close was added and never removed. In production the next
hostd start kills it, but only if hostd starts again; in tests the env
removed the ledger with the dir. With a restart on the same DataDir, the
old host's late `add`/`remove` also rewrote the ledger file the new host
had just taken over.

## Change

- `hostd/liveinstances.go` (new): `liveInstances`, the set of instances
  that may have a process. An instance joins it before its process starts
  (`startProc`, `bootVM`) and leaves when `stop()` is done. `Close` calls
  `stopLiveInstances` after the workloads' `stopAll`: it closes the set and
  stops every instance still in it (in parallel), so a start that comes
  later fails before it spawns anything (`errHostClosed`).
  - `startProc` (used by `spawn` and `spawnNode`) holds `inst.mu` from its
    check of `stopping` until it has published `inst.cmd`; `stop()` sets
    `stopping` before it reads `inst.cmd` under `inst.mu`. So what `stop()`
    signals is the process that runs, or none starts.
  - `runOneOff`: the one-off `workerd test` runs that make Pyodide
    snapshots (`pysnapshot.go`, `pysnapshot_dedicated.go`) are killed by
    `stopLiveInstances` too, which waits for them.
- `hostd/workload.go`: `stop()` holds a new `stopMu`, so every caller
  returns only once the instance is stopped, and leaves the set at the end;
  `spawn` and `bootVM` use `startProc`/`joinLocked` (net fewer lines).
- `hostd/restart.go`: `startupError` returns `errInstanceStopped` once the
  instance is stopping, so `waitHealthy` (and the deploy) end at once
  instead of polling a stopped instance for 20 s; `hostd/node.go`:
  `waitNodeHealthy` likewise.
- `hostd/node.go`: a node app's exit reaps its process group with
  `reapGroup` (SIGKILL, then wait until it is empty), as workerd's does; it
  used to send SIGKILL and move on, so `stop()` could return with the
  app's own children still dying.
- `hostd/host.go`: the `insts` field and one call in `Close`.
- `internal/devreap`: `Guard` sends the watchdog each dir's options as a
  JSON line (dir, the dir with symlinks resolved, pid, programs, Keep). The
  watchdog reaps with those, so it kills a dir's processes (matched by
  command line, as before) even after the dir and its owner file are gone.
  A dir whose owner file names another pid by then is left alone.
  `ReapStale`'s rule is unchanged: a dir without an owner file is not
  touched. The watchdog lists processes once for all its dirs (it used to
  run `ps` per dir). New: `Find` (pids with command lines) and `Kill`. On
  Linux a removed cwd reads `<path> (deleted)`; the suffix is stripped.
- `hostd/hostdtest/leftovers.go` (new): `ReapLeftovers(t, dir)` kills the
  workerd and node processes whose command line names dir and fails the
  test naming them. Called before the dir is removed by `hostdtest.Start`'s
  cleanup (after every host of the env is closed), `TestCLISingleProcess`
  (`tw-sp-`) and `e2e/placement`'s `TestSmartPlacementHermetic` (`tw-sp-`).

## Tests added

- `hostd/closestarting_test.go` `TestCloseStopsStartingWorkerd`: deploys
  with a workerd wrapper that marks it was spawned and waits 3 s before it
  execs workerd, calls `Close` while that start is in flight, waits for the
  deploy to end and checks `devreap.Processes(e.Dir, "sh")` is empty and
  the deploy failed with "instance stopped". Without the fix (hostd files
  at 9007d856): `Close left workerd running … pids [70261]; the deploy
  active`.
- `hostd/liveinstances_internal_test.go`: a start after `stop()` or after
  Close is refused before anything runs; `stopLiveInstances` stops an
  instance no workload switched to and waits for one an undeploy is still
  stopping (its process exits 0.5 s after SIGTERM); Close kills a one-off
  run and waits for it.
- `internal/devreap` `TestGuardRemovedDir`: the owner guards three dirs and
  starts a child per dir; the test removes one dir, gives another's owner
  file to another pid, and SIGKILLs the owner. The watchdog kills the
  removed dir's child and leaves the other owner's dir and child alone.
  Without the devreap change: `the removed dir's child: still there after
  15s`.

## Commands and results

"Leaks" counts the `workerd serve` processes with PPID 1 whose command line
names this worktree's `node_modules/.bin/workerd`; before every run it was 0.

- Repro on master (9007d856): `go test -race -count=50 -run
  '^TestFenceClosesOpenWebSockets$' ./hostd/`, load 13 rising to 25: ok
  (89 s), **6 leaks**, all `run-h2/i1-…` (killed afterwards).
- The same with temporary log lines in `deploy` and `Close` (30 runs): one
  leak, the timeline above. Reverted.
- With the fix, the same 50 runs twice, at load 34 rising to 49 and 46 to
  54 (18 CPU busy loops I started for it, as other sessions' load had
  dropped, plus theirs): ok (96 s, 92 s), **0 leaks** after each.
- `TestCloseStopsStartingWorkerd`: passes with the fix; fails with hostd's
  files at 9007d856 (above). `TestGuardRemovedDir`: passes; fails with
  master's `devreap.go` (above).
- `go test -race -count=3 -run
  'TestStartProcRefused|TestStopLiveInstances|TestWaitHealthyDuringRestart|TestReapGroup'
  ./hostd/`: ok.
- `go test -race -count=1 -v ./internal/devreap/`: ok.
- `go test -race -count=1 -run TestDevSIGKILL ./cmd/tw/` (the watchdog's new
  pipe format, end to end through `tw dev`): ok.
- `go test -race -count=1 ./hostd/...`: ok; the hostd package again at load
  56 to 61: ok (282 s), no `ReapLeftovers` failure, 0 leaks.
- After merging origin/master (18c0f660): `make lint test`: ok (5 min 47 s,
  80 packages ok), 0 leaks after. No test elsewhere failed the new
  `ReapLeftovers` check, so none is gated.
- `make e2e-placement`: ok (41 s: TestD1SurvivesRestartAndMove,
  TestUpJoinHermetic, TestSmartPlacementHermetic, TestR2MoveBetweenHosts),
  0 leaks after.
- `make e2e-tw-upgrade` (Close now also stops the instances still starting,
  and a node app's exit waits for its process group): ok (3 min 7 s:
  TestJoinedHostFleetUpgrade, TestTwUpgradeSingleMachine, TestUpDownBudget),
  0 leaks after.
- `make changes-check`: ok (no upgrade-relevant paths changed), so no
  `changes/` fragment.

## Not fixed here

- Other `ShortDir` users (the `e2e/dataplane`, `e2e/locks`, `e2e/queues`
  dirs, `cmd/tw`'s `tw-cli-`, `tw-oa-` and others) don't call
  `ReapLeftovers`, so a leak there doesn't fail the test. Their watchdog now
  kills it when the test binary exits, dir or no dir.
- A microVM boot (`bootVM`) that finishes just as Close runs: if it joins
  `h.insts` after Close closed the set, `bootVM` stops the VM itself, but
  Close doesn't wait for that. Close cancels the boot's context first, so
  only a boot that had already returned is affected.
- `childreap.go`: a child is recorded just after `cmd.Start` returns, so a
  SIGKILL of hostd in between leaves it unrecorded (as before).
- A deploy whose `startInstance` returned just before Close still switches
  to the (now stopped) instance and runs its later steps (Service sync,
  public ingress) against the closing host. No process is left, but they
  can log errors.
