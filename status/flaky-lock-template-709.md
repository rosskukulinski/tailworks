Last update: 2026-12-09 17:30 PT. TestLockTemplate leases no longer race the wall clock under load (#709).

## What changed

Test-only (`hostd/locks_test.go`). The lock template decides expiry with
workerd's `Date.now()` inside the Durable Object, which the Go test can't
move, so "a clock the test controls" isn't available without changing the
template. Instead, each subtest's lease is now long enough for its steps:

- `RenewAndReleaseOnlyByHolder`: leases 2 s -> 10 s (the template's
  `MAX_TTL_MS` cap), and the not-holder / wrong-token checks moved before
  the renew, so the release follows the renew directly. Failures now print
  the elapsed time between the steps.
- `ExpiresWithoutRenewal` (same exposure: the contender must reach a 1 s
  lease before it expires): lease 1 s -> 3 s; polling deadlines 10 s / 5 s
  -> 15 s / 15 s. Adds about 2 s to the test.
- `TokensStrictlyIncrease`: acquire -> release leases 5 s -> 10 s.

Checked and left alone: `ClientWithLockRenewsAndFences` and
`KillHolderReleases` (3 s leases from #196 / #136), `KillLockObjectStopsIt`
(10 s lease, kill marker wins regardless), `RedeployKeepsHolderTokenCarriesEpoch`
(10 s lease across a redeploy that takes ~0.25 s; it can't go above the
10 s cap without deploying the template with a different `MAX_TTL_MS`).

## Tests

- `go test ./hostd -run 'TestLockTemplate$' -count=5 -v` while
  `go test ./hostd/... ./netd/... ./mgmt/... -count=2` ran alongside
  (load average 8-12): 5/5 PASS.
- `make lint test`: see PR.
- `make e2e-locks`: not run; nothing outside the test file changed.
