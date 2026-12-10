Last update: 2026-12-09 17:55 PT. Deflake the hostd Queues suite (TestRealMgmtStores/Queues, TestQueues) on loaded runners (#392).

# flaky-realmgmt-fence

Follows `status/deflake-392-stores.md`, which moved mgmt's
`TestQueuesDelayRetriesDLQ` to a step clock, fixed KV/TTL and raised the
Queues `FenceAfter` from 1 s to 3 s. The sightings since then
(`TestRealMgmtStores/Queues/MetricsAndLimits` and `/Queues` with 503
`upstream_unavailable` from the 3 s stall fence; `MaxRetriesDeadLetter`
timing out) were all in hostd's `testQueues`.

## What changed (tests only)

- `testQueues` (`hostd/queues_test.go`): `FenceAfter` 3 s → 5 s, as #598
  did for the other store suites. A stalled runner no longer fences the
  workload in the middle of ordinary subtests.
- Every delivery wait uses one failure-only bound, `deliveryWait` (60 s),
  instead of 15/20/30/45 s each; the DLQ poll uses it too. A passing run
  takes no longer. Where timing is the behaviour (DelaySeconds,
  RetryWithDelay, BatchByTimeout), the tight lower bound on the
  delivery's own timestamps stays, with a comment saying so.
- `SlowHeartbeatReleasesBatch`: the heartbeat delay is 7 s (stale 5 s in,
  as `FenceAfter` is now 5 s), and the fixture's slow-once run is 12 s
  instead of 8 s (`hostd/testdata/apps/queues/src/index.js`), so the
  fence still lands while the run is in progress, with room to spare.
- `FencedHostConsumesNothing` waits up to 20 s for the fence (was 10 s).
- mgmt `TestQueuesDelayRetriesDLQ` is unchanged: it already runs on a step
  clock and hasn't failed since.

## Tests

With 14 CPU burners running on an 18-core Mac (load average 12–18):

- `go test -count=5 -run 'TestRealMgmtStores|TestQueues$' ./hostd/`: all
  5 runs pass, every subtest (441 s).
- `go test -count=5 -run TestQueuesDelayRetriesDLQ ./mgmt/`: pass.
