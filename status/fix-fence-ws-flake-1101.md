Last update: 2026-12-13 PT. #1101: the abort never missed the flow; the fenced node closed 50 ms after it, so a RST that left late or was lost left the caller hanging. A node with flows now lingers 5 s.

# fix-fence-ws-flake-1101

## Finding

`hostd TestFenceClosesOpenWebSockets` failed once in a local `make test` at
load ~32 with "the open WebSocket to the fenced copy was not closed within
10 s of the revoke": the socket wasn't closed at all, a different symptom
from the millisecond bounds of #653 and #799.

The abort didn't miss the flow. With temporary diagnostics in
`closeNodes` and netd's `Kill` (not committed), every run's kill of the
workload's node reset its one flow, the WebSocket, 0.1–0.25 ms after
`closeNodes` started. The WebSocket opens long before the revoke, and a flow
can't register after the abort anyway: `track` checks the state under the
lock that `Kill` sets it under.

What can miss is the RST's delivery. `Kill` aborts each flow, which queues
one RST, keeps the node up for `KillFlushDelay` (50 ms), then closes it.
`tsnet.Server.Close` drops whatever hasn't left yet (netstack's link
queue, WireGuard, DERP). The RST is sent once. If it hasn't left within
50 ms (a goroutine starved on a loaded runner with `-race`), or is lost, or
arrives out of order and draws a challenge ACK, the only other RST would be
netstack's answer to the caller's next segment. That needs the node up, and
it's gone. The caller's socket then stays open until its own TCP timeout,
minutes later.

| Experiment (temporary hook: the test client drops RSTs from the node) | Runs | Result |
| --- | --- | --- |
| no drop, alongside `go test -race ./netd/`, up to 3 copies at once (load 10–35) | 230 | all pass; abort → client sees the reset: median 0.42 ms, p90 0.91 ms, max 7.0 ms |
| `KillFlushDelay` 0 (close right after the abort) | 20 | all pass (the RST still left first) |
| drop RSTs for 30 ms after the first | 3 | all pass: a later RST, answering the client's next write, got through while the node was up |
| drop for 70 ms (just over the 50 ms) | 3 | all fail: "not closed within 10 s of the revoke", as in #1101 |
| drop for 300 ms | 3 | all fail, same message |

The natural failure didn't reproduce in those 230 runs. #1101 was a full
`make test` at load ~32: 50 ms is about 7 times the worst delay measured
here, so it takes a heavier stall than these runs saw.

## Change

- `netd`: `KillOptions.Linger`. A kill that reset flows keeps the node up
  (listeners closed, serving nothing) for that long, then closes it in the
  background on the tombstone's timer. Create of the same ID and
  `Registry.Close` end it at once, as for a tombstone. A node with no flows
  closes at once, as before. `Registry.EndLinger(id)` ends one now. The
  linger doesn't keep attracting Service traffic: `Kill` still withdraws
  the node's Service advertisements and closes its listeners at the abort
  (step 1 in `netd/kill.go`). Only the node's teardown waits.
- `hostd`: `closeNodes` kills with `Linger: fenceLinger` (5 s). While the
  node is up, netstack answers the caller's next segment (a write or a
  retransmission) with another RST. `rejoinObjects` calls `endLingers`
  first, so a workload that comes back here within the linger closes its
  old nodes concurrently and outside `h.mu`, not one by one under it in
  Create (~200 ms each).
- `netd/nettest`: `Node.LoseRSTs(src, d)` drops the RSTs a test node
  receives from src for d (tstun's inbound hook through tsnet's `Sys`).
- Tests: `hostd.TestFenceResetsCallerAfterLostRST` (the client loses
  every RST from the fenced node for 500 ms; it must still be reset), and
  `netd.TestKillLinger` (Kill returns without waiting; the node refuses new
  connections until `EndLinger`, after which they time out; a node without
  flows doesn't linger). `TestFenceClosesOpenWebSockets` keeps its
  millisecond bounds; its 10 s wait is now labelled a failure detector, and
  its setup is shared (`openWSFence`).

No `security/LEDGER.md` row covers the fence's reset of open connections,
so the ledger is unchanged. `make changes-check`: ok, no fragment needed.

## Tests

All local (macOS arm64) with `-race`; "load" is the 1-minute load average.

- `TestFenceResetsCallerAfterLostRST` (`go test -c -race` binary,
  `-test.count=5`): 5/5 pass (reset ~750 ms after the move, 12 RSTs lost).
  With `Linger` taken out of `closeNodes`: 3/3 fail ("not reset within
  30 s of the move (3–4 RSTs from it lost)").
- `go test -race -count=3 -run '^TestKillLinger$' -v ./netd/`: 3/3 pass.
  With the `Linger` branch taken out of `Kill` (`-count=1`): fails
  ("lingering node: a new connection timed out, want refused").
- Related hostd tests, one run each (`-test.run 'TestWorkersKVMove|
  TestContainerFence|TestStallFence|TestStatusLeavesOut|TestFence|TestMM_F9|
  TestDOStorage|TestRejoin|TestKill|TestUndeploy|Move'`): pass.
  `TestWorkersKVMove` moves away and back within the linger, so
  `endLingers` runs.
- Stress on the merged head `ed8c8eac`, alongside
  `go test -race -count=3 ./netd/` (load 5–11; the netd run passed too):
  - `go test -race -count=50 -v -run '^TestFenceClosesOpenWebSockets$'
    ./hostd/`, two copies at once: 100/100 pass (`ok` 77.774 s and
    77.688 s). Close relative to the test's revoke timestamp: median
    −0.68 ms, p90 0.43 ms, max 8.98 ms. It can be negative because that
    timestamp is when the poll saw the workload stopped.
  - `go test -race -count=10 -v -run '^TestFenceResetsCallerAfterLostRST$'
    ./hostd/`: 10/10 pass (reset 650–785 ms after the move, 12–13 RSTs
    lost).
  - `go test -race -count=5 -v -run '^TestKillLinger$' ./netd/`: 5/5 pass.
  - Before the final master merge, the same two `-count=50` copies
    alongside the same netd run: 100/100 pass.
- `make lint`: pass on the merged tree (`ed8c8eac`). check-changes: "ok
  (no upgrade-relevant paths changed)". check-secrets: ok.
- `make test`: pass (exit 0) on the merged tree (`ed8c8eac`), started at
  load 15.4 (netd 100.6 s, hostd 336.3 s, mgmt 228.7 s; 76 Go packages ok;
  JS suites 0 failures). It also passed on `2e7f1127`, before that merge,
  started at load 15.1.
- `make e2e-placement`: pass, 4/4 (`TestD1SurvivesRestartAndMove`,
  `TestUpJoinHermetic`, `TestSmartPlacementHermetic`,
  `TestR2MoveBetweenHosts`), 63.6 s, on `2e7f1127`. The master merge after
  it brought no netd or hostd changes.
- Skipped: the AGENTS.md table's other suites. This change touches no
  mgmt, store, workerd pin, Queues, locks or upgrade-relevant paths.

## Not covered

A caller that never sends again after its RST is lost (an idle reader
with no keepalive) still learns of the reset only from its own keepalive
or timeout. Nothing on the server side can reach it: gVisor sends the RST
once.
