Last update: 2026-12-13 09:27 PT. Deflaked TestContainerFenceInheritance (#1079) and TestDevParity (#1080); `tw dev --inspector-port 0` now picks a free port.

# fix-test-flakes-1079-1080

## #1079 TestContainerFenceInheritance: the host fences itself during setup

Cause: the test runs with FenceAfter 1 s and HeartbeatEvery 100 ms under
`t.Parallel()`. On a loaded runner the host can go 1 s without a
successful heartbeat before the partition starts. The stall fence
(`hostd/stallfence.go`, #501) then refuses the fenced workload's requests
with `upstream_unavailable` until the next heartbeat succeeds, and the
setup exec failed (CI run 49077868952, PR #1064). That is the ingress gate,
not the tick fence: against fakemgmt a heartbeat fails only under
`SetHeartbeatsDown`, so nothing is stopped before the partition.

Fix, test only (`hostd/containers_fence_test.go`): the setup's `start` and
`exec` calls retry while the answer is `upstream_unavailable`, up to 30 s
each, and log how many times they were refused. The gate refuses at
hostd's ingress, before the object, so a retry never starts anything
twice. FenceAfter stays 1 s, and nothing after `SetHeartbeatsDown(true)`
changed: the test still fails if the fence never stops the fenced
workload's container, or if the `"fence": "never"` workload's container is
stopped or unusable.

## #1080 TestDevParity: the inspector port it picked was taken

Cause: the test picked the inspector port by listening on `127.0.0.1:0`,
reading the port and closing the listener, then passed it to
`tw dev --inspector-port`. Between the close and tw dev's bind (all of
tw dev's start-up, bundle included), a parallel test in `cmd/tw` took the
port (master CI at 2dc9798a).

Fix, the preferred option from the issue:

- `tw dev` (own commit): an explicit `--inspector-port 0` now serves the
  inspector proxy on a free loopback port, as `--port 0` and
  `--console-port 0` already do. The `inspector` event's `addr` and the
  `inspector on …` line give the bound address (the VS Code hint names the
  picked port, not 0). Without the flag there is still no inspector
  (`-1` inside tw dev, from `flagGiven`). Before, 0 meant no inspector.
  devInspector no longer suggests `--inspector-port 1` when it can't bind
  port 0. Help text (`docs/cli.md` regenerated), `docs/dev-debugging.md`
  and `changes/fix-test-flakes-1079-1080.md` (`kind: fix`) updated.
- `TestDevParity` passes `--inspector-port 0`, requires the event's
  address to be loopback with a non-zero port, and fetches `/json/list`
  through it. `TestWantSourceMap` covers -1 (off), 0 and 9229.

## Tests

All on macOS arm64, on a machine shared with other agents' jobs (a full
`make test` with `-race` and `make e2e-multimgmt` ran in other worktrees
for most of it). The repeated runs, the mutants and the package run each
waited for a 1-minute load average of 16 or less before starting. "Load"
is the 1-minute load average at the start, then the range sampled every
30 s during the run.

- `make lint`: pass (`check-changes: ok (no upgrade-relevant paths
  changed)`; the new fragment's front matter validates).
- `go test -race -count=20 -v -run TestContainerFenceInheritance ./hostd/`
  (load 11.8, then 11.7 to 33.2): 20/20 pass; the fenced container
  stopped 988 ms to 1.178 s after the partition. No run met the stall
  fence in setup by itself (no `setup …` log line).

  ```
  --- PASS: TestContainerFenceInheritance (5.81s)
  PASS
  ok  	github.com/rosskukulinski/tailworks/hostd	119.861s
  ```

- Stall injected by hand (not committed; one run each, at load 34):
  `e.FM.DelayHeartbeat(3 * time.Second)` and a 1.5 s sleep just before the
  setup loop. The old test
  fails as on CI: `exec: map[code:upstream_unavailable detail:this host has
  had no successful heartbeat to mgmt for 2s (fence window 1s): …`. The new
  one passes: `setup 100.64.0.3 /f/a/start: upstream_unavailable 15 times
  before the partition (stall fence)`, then `fenced container stopped
  1.049s after the partition began`.
- Mutants by hand (not committed), each must fail, and does:
  - no `SetHeartbeatsDown(true)`, so the fence never fires (load 13.2):
    `fenced workload's container after 31.007904541s: {… State:running …}`,
    `--- FAIL: TestContainerFenceInheritance (32.08s)`.
  - the `nofence` workload deployed with the fenced files (load 11.5):
    `"fence": "never" workload's container was stopped: {… State:stopped
    …}`, `--- FAIL: TestContainerFenceInheritance (5.06s)`.
- `go test -count=10 -v -run TestDevParity ./cmd/tw/` (load 13.8, then
  26.8 to 38.1, beside the other worktree's `make test`): 10/10 pass,
  7.2 s to 34.0 s each.

  ```
  --- PASS: TestDevParity (7.94s)
  PASS
  ok  	github.com/rosskukulinski/tailworks/cmd/tw	112.897s
  ```

- By hand: `tw dev <hello app> --port 0 --inspector-port 0` printed
  `inspector on 127.0.0.1:56041 · … · VS Code: attach to port 56041`, and
  `/json/list` through that port listed the tenant target at
  `127.0.0.1:56041/tenant`. Without the flag there was no inspector line.
- `go test -count=1 ./hostd/ ./cmd/tw/` (load 15.2, then 13.0 to 49.7):

  ```
  ok  	github.com/rosskukulinski/tailworks/hostd	222.391s
  ok  	github.com/rosskukulinski/tailworks/cmd/tw	112.744s
  ```

- `make test-docs` (load 10.7): pass (docs, agent, internal/catalog,
  internal/compatdoc, and the CLI reference and doc tests in cmd/tw).

Not run: the extra suites in AGENTS.md's table. None covers what changed
(two tests, and a `tw dev` flag that only `TestDevParity` drives).

## Notes

- Residual, not changed here: hostd picks each workerd's own inspector
  port the same way (`hostd/inspector.go` `inspectorArgs`: listen on
  `127.0.0.1:0`, close, pass it as `--inspector-addr`). Its window is one
  workerd start, not all of tw dev's start-up, and closing it needs a
  design choice (workerd can't report a port it picked itself), so it is
  only noted.
- Same pattern in a test helper: `cmd/tw/backup_hostd_test.go`
  `startCounterWorkerd` picks a workerd socket port by listen and close.
  Not seen failing.
