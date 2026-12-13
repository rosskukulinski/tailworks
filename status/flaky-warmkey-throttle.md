Last update: 2026-12-12 18:30 PT. Flaky TestWarmKeyRefillRespectsThrottle fixed at its cause (#956).

# flaky-warmkey-throttle

## Problem

`mgmt.TestWarmKeyRefillRespectsThrottle` failed on master CI after #916
(commit 894c6aac: `the warm key was not used: credential after 3.04s`) and
once on PR #942, unrelated to either change.

## Root cause

A timing assumption in the test, not a bug in the pool or the throttle's
pacing:

- The pooled path (`adoptWarmKey`) takes no throttle token. Locally it
  releases the credential in ~10 ms, even with three full `mgmt` runs and
  24 busy loops beside it. On CI the store work (one SQLite connection
  shared with the 50 ms pool loop) and the race detector stretched it to
  3 s.
- The test inferred "the warm key was used" from "credential within 2 s".
  That time says nothing about which key was released. A fresh mint would
  arrive at the next token, ~6 s after the seed key, which, depending on
  setup time, can be anywhere from about 3 s after `t0` upward.
- The next check (`sleep 2 s`, then "still one key") had the same flaw: after
  a slow credential it ran after the next token was legitimately due.

The fix follows #417: assert what happened.

- The released credential must be the seed key's secret (a fresh mint would
  be a second key at the API).
- The refill must reach the fake API at least 4 s after the seed key
  (10/min, burst 1). The fake API records the times (`fakeTS.keyCreatedAt`).
  This replaces both the "no second key within ~3 s" check and the
  "refill ≥ 4 s after the seed was observed" check, and is tighter than
  either: it times the API calls themselves, not when the test happened to
  poll.

## Throttle fix found on the way

`refill` credited elapsed time from the ms-truncated `Last` to the precise
`now`, so every `Reserve` counted its sub-ms remainder again on the next
call: up to 1 ms of extra budget per call (about 0.1 s per 6 s token when
polled every 50 ms, as the pool loop does in tests). It now counts elapsed
time in whole ms. `TestThrottleRefillSubMillisecond` (new file
`mgmt/throttlerefill_test.go`) failed on the old code (token back after
5.9 s) and passes now. In production the pool ticks every 2 s, so the
effect there was small, but the throttle was getting ahead of the budget.

## Tests

- `go test ./mgmt -run 'TestWarmKeyRefillRespectsThrottle$' -count=50 -race -v`: 50/50 pass, twice
  (refill gap 5.99 to 6.06 s, warm credential 8 to 26 ms).
- Under load: `mgmt.test -test.run 'TestWarmKeyRefillRespectsThrottle$' -test.count=30 -test.cpu 1,2 -test.parallel 60`
  (race build) alongside two full `mgmt` package runs and 24 `yes` busy loops: 60/60 pass.
- Before the fix, 160 runs under similar load did not reproduce the CI failure locally (the pooled path never
  got near 2 s here); the root cause is from reading the code and the CI timings.
- `go test ./mgmt -run 'Throttle|WarmKey|Warm' -count=1 -race`: ok.
- `make lint`: ok. `make changes-check`: ok (nothing upgrade-relevant).
- `make test` (offloaded to mbp, after merging origin/master): all packages ok except one
  unrelated netd load flake, `TestService/KillWithdraws` (`serve-config: context deadline exceeded`).
  Rerun locally, `go test ./netd -run '^TestService$'`: ok. The `mgmt` package passed.
