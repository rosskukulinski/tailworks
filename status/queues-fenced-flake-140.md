Last update: 2026-12-22 18:55 PT. #140: FencedHostConsumesNothing raced mgmt seeing a cancelled pull end; test timing, not a fencing gap.

# queues-fenced-flake-140 (#140)

## Root cause

Test timing. On self-fencing, hostd cancels every consumer loop's long poll
at once (`stopConsumers`, queuefence.go) before it stops the workload. The
test treated "PID is 0" as "no pull is live at mgmt", but the fake (like
mgmt) only ends a pull once the closed connection reaches its handler.
Under load that takes a few milliseconds, and the test reads its claims
baseline and sends `op1` just after the PID check. A message sent in that
gap is claimed for a caller that has gone. hostd never reads it (its
request context is cancelled, and a batch that did come back would not run:
`invokeQueue` under a cancelled context is `errNotRun` and is handed back),
and mgmt hands it back (`mgmt/queueclaimgone.go`) or its lease expires. The
fenced host didn't consume anything. The test was counting mgmt-side claims
for a pull hostd had already abandoned.

Evidence:

- Instrumented stress (8 processes × 6 full `TestQueues` runs,
  GOMAXPROCS=1, 12 CPU hogs): stopConsumers to the fake's pull end took
  1–17 ms. The fake saw the last pull end only 4 ms before the baseline in
  the tightest run. No failure in 48 + 48 + 47 runs, but the margin is
  only scheduling.
- Delaying the fake's view of the cancellation by 300 ms (temporary
  instrumentation, not committed): the old test failed 4/4 with exactly the
  CI message ("the fenced host claimed 1 message(s)"). The new test passed
  4/4.

## Fix (test only)

- `fakemgmt.QueuePullsInFlight` (new `hostd/fakemgmt/queuepulls.go`) and the
  same hook on `realHooks`: hosts' pulls of a queue that mgmt is answering
  now.
- FencedHostConsumesNothing waits until mgmt has no pull in flight before
  it takes the baseline and sends. After that, a claim can only come from a
  pull the fenced host started. It also asserts that no pull is in flight
  at the end.

## Tests

- `go test -count=3 -run 'TestQueues$|TestRealMgmt.*/Queues' ./hostd`: ok (fake and real mgmt).
- `make lint`: ok (local). `make test` (offloaded to mbp with mbp-test.sh): ok, exit 0.
- Not run: `make e2e-queues` and `make e2e-multimgmt`. The change touches only tests and test hooks (hostd/fakemgmt, hostd/hostdtest), no product queue or fencing code.
