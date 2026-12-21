Last update: 2026-12-20 18:30 PT. Flaky TestAPIRateLimitBehindTailnetHandler fixed (#1150).

# fix-ratelimit-clock-1150

## What changed

`TestAPIRateLimitBehindTailnetHandler` (`mgmt/ratelimit_test.go`) sent a
burst of four requests through the mgmt `testEnv` handler on the wall
clock and expected the fifth to get 429. On a loaded machine the burst
took more than about 0.5 s, the bucket (2 rps) refilled a token, and the
fifth got 200.

`APILimiter` already had an injectable clock (`now func() time.Time`),
which `TestAPIRateLimitPerCaller` holds still. The flaky test now holds
it still too. Its assertions are unchanged: it checks that the bucket is
keyed by the WhoIs node (a new source port is still limited) and that
mgmt's own node is exempt, not the refill rate. The other tests in the
file don't count on a burst: `TestAPIRateLimitPerCaller` already used the
fixed clock, and the in-flight tests check the in-flight pool, whose
callers stay far under their default burst.

No production code changed.

## Tests

- `go test -race -count=20 -run 'RateLimit' ./mgmt/` while `make test`
  ran alongside (load average 20 to 35): ok (45 s).
- That concurrent `make test` failed only `TestWorkersKV/DeleteAndLimits`
  (an HTTP client timeout under the deliberate extra load; unrelated, no
  limiter involved).
- `make lint test` after merging `origin/master` (792e4fb5): ok.
- `make e2e-multimgmt`: not run; the change is test-only (no mgmt code
  that replicas run changed).
