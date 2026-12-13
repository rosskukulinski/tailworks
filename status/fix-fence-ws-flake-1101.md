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
  closes at once, as before. `Registry.EndLinger(id)` ends one now.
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

- `TestFenceResetsCallerAfterLostRST` with the fix: 5/5 pass (reset ~750 ms
  after the move, 12 RSTs lost). With `Linger` taken out of `closeNodes`:
  3/3 fail ("not reset within 30 s of the move (3–4 RSTs from it lost)").
- `TestKillLinger`: 3/3 pass; fails with the `Linger` branch taken out of
  `Kill` ("lingering node: a new connection timed out, want refused").
- `go test -race -run 'TestFenceClosesOpenWebSockets$' -count=50`, two
  copies at once alongside `go test -race -count=3 ./netd/`: 100/100 pass.
- Related hostd tests (`TestWorkersKVMove`, which moves away and back
  within the linger, `TestContainerFence*`, `TestStallFence*`,
  `TestR2IndexSurvivesMove`, `TestKill*`, `TestRejoin*`): pass.
- `make lint`: pass.
