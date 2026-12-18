Last update: 2026-12-17 23:30 PT. Deflake mgmt TestContainerPlacement (#1136) and hostd SlowHeartbeatReleasesBatch (#1137). Test-only.

# fix-flakes-1136-1137

## What the failures were

Both come from the same `make test` run on mbp (2026-12-17, the #1130
work; log kept at `/tmp/cron1130/mbp-test.log` on mini). In both, the wall
clock moved much further than the test's own monotonic clock:

- **#1136** `TestContainerPlacement/pinned_to_the_containers_host` failed
  with `host "hx" is not live (no heartbeat within 10s)`, in a subtest that
  took **6.46 s** by the test's clock. Liveness is
  `store now - last_seen <= HostLeaseTTL` (10 s) on the store clock, which
  for SQLite is the wall clock. So the wall clock moved more than 10 s while
  the monotonic one moved less than 6.5 s.
- **#1137** `sh1` was sent at workerd time `…920689` and delivered only as
  `Attempts:2` at `…5082900`, **162 s** later by the wall clock, in a
  subtest that failed after 63 s by the test's clock (1.5 s sleep + the
  60 s `deliveryWait`). About 100 s of wall time passed that the monotonic
  clock didn't see. Past the message's 3 s visibility and the workload's
  45 s lease, a counted attempt is the correct product behaviour.

Go's monotonic clock on macOS doesn't count time the machine is asleep, and
mbp sleeps unless something holds it awake (`~/.claude/scratch/mbp-test.sh`
doesn't run `caffeinate`; mbp was unreachable over ssh while this branch
was in progress). The likely cause is that mbp slept during the run. CPU
load alone didn't reproduce either failure (below).

The fixes below make each test independent of what they assumed about wall
time. Nothing in hostd survives a 100 s sleep in the middle of a lease, so
**the runner should also be kept awake** (`caffeinate -i` around the remote
`make` in `mbp-test.sh`). That's outside this repo, and this branch doesn't
change it.

## What changed (tests only)

- `mgmt/tier_test.go` `tierTestMgmt` (used by TestContainerPlacement,
  TestPlacementTier*, TestContainerPlacementStickyHolder,
  TestCronHandover*, TestCronLastHandedToNewHost,
  TestDeployContainersCapacityAndReplace):
  - its store clock is now `monoClock`: the wall time at start plus the
    monotonic time since. It runs at the real rate but never jumps when the
    machine sleeps or the wall clock is stepped.
  - it calls `keepStoreHostsLive`, as `newTestEnv` and `newRegEnv` already
    do, for a runner that really stalls for more than HostLeaseTTL between
    RegisterHost and Deploy.
  - A frozen `stepClock` was tried first. It broke
    TestCronLastHandedToNewHost and TestCronHandoverOnMove under `-count=3`
    (a move needs the clock to advance), so it was dropped.
- `hostd/queues_test.go` `SlowHeartbeatReleasesBatch` and the queues fixture
  (`hostd/testdata/apps/queues/src/index.js`):
  - The fixture records when a slow-once run starts (`GET /slow-started?k=`).
    The subtest polls for that, with `deliveryWait` as a failure-only bound,
    and only then stalls the heartbeat. Before, it slept 1.5 s and assumed
    queue() was running. On a loaded runner a late claim meant the stall
    could cancel a pull, or nothing, instead of the run.
  - New check: sh1's attempt-1 record must come from a run that started
    after the slow one, so the slow run really was cancelled and handed
    back. Before, the subtest passed even if the stall missed the run (the
    slow run just finished as attempt 1). With the heartbeat delay removed,
    it now fails: `sh1 was not cancelled and redelivered`.

## Tests

Load in the VM: Lima `twd-dev` (Linux arm64, 8 vCPUs), 16 × `yes > /dev/null`
(2× cores, load average ~15–16), test binaries built with
`go test -c` from a `git archive` of the branch.

| Command | Result |
| --- | --- |
| Before, VM, 16 burners: `mgmt.test -test.run '^TestContainerPlacement$' -test.count=20` | 20/20 pass (didn't reproduce: each subtest takes ~0.2 s, far from 10 s) |
| Before, VM, 16 burners: `hostd.test -test.run '^TestRealMgmtStores$/^Queues$/^SlowHeartbeatReleasesBatch$' -test.count=20` | 20/20 pass |
| Before, VM, 16 burners: `hostd.test -test.run '^TestRealMgmtStores$' -test.count=6` | 6/6 pass |
| Before, VM, 32 burners, `GOMAXPROCS=2`: `hostd.test -test.run '^TestRealMgmtStores$' -test.count=8` | 8/8 pass |
| Before, Mac, injected `time.Sleep(HostLeaseTTL + time.Second)` between RegisterHost and Deploy (not committed): `go test -run '^TestContainerPlacement$/^no_containers:_by_capacity$' ./mgmt` | **FAIL** `no_host: no eligible host (ha: not live; hp: not live)` |
| After, same injected 11 s stall, `…/^pinned_to_the_containers_host$` | ok |
| After, VM, 16 burners: `mgmt.test -test.run '^TestContainerPlacement$' -test.count=20 -test.v` | 20/20 pass |
| After, VM, 16 burners: `mgmt.test -test.run '^(TestPlacementTier\|TestPlacementTierStickyHolder\|TestContainerPlacementStickyHolder\|TestCronHandover.*\|TestCronLastHandedToNewHost\|TestDeployContainersCapacityAndReplace)$' -test.count=20` | PASS |
| After, VM, 16 burners: `hostd.test -test.run '^TestRealMgmtStores$/^Queues$/^SlowHeartbeatReleasesBatch$' -test.count=20 -test.v` | 20/20 pass (10.8–15.6 s each) |
| After, VM, 16 burners: `hostd.test -test.run '^(TestQueues\|TestRealMgmtStores)$' -test.count=3 -test.v` | SlowHeartbeatReleasesBatch 6/6 pass (both backends). One unrelated failure: `TestRealMgmtStores/Queues/RetryWithDelay` got `r1` twice in one batch, filed as #1141 |
| After, VM, unloaded, heartbeat delay removed (negative check, not committed) | **FAIL** `sh1 was not cancelled and redelivered` |
| Mac: `make lint` (after merging origin/master) | ok |
| Mac: `make test` (after merging origin/master) | ok (exit 0) |

## Left open

- #1141 (filed, `flaky-test` + `needs-decision`): a slow fill pull in
  `claimBatch` can put the same message twice in one batch, because
  nothing extends the first claim's lease until `runBatch`. It surfaced as a
  `RetryWithDelay` failure under load.

- Keep mbp awake during remote test runs (`caffeinate -i` in
  `mbp-test.sh`). Not in this repo.
- Other bare-`Mgmt` test helpers that register hosts without
  `keepStoreHostsLive` (`embedded_host_test.go`, `pushtarget_test.go`,
  `queueclaimgone_test.go`) haven't flaked. I didn't change them.
- `newTestEnv` still uses the wall clock as its store clock. A runner that
  sleeps through a test built on it can still see its hosts go stale until
  the next `keepStoreHostsLive` tick (≤ 1 s after waking).
