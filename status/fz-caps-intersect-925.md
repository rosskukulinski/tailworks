Last update: 2026-12-12 18:10 PT. caps.Intersect is idempotent (FZ-05, #925); FuzzIntersect asserts it unconditionally.

# fz-caps-intersect-925

## What changed

- `internal/caps/caps.go`: after collecting a cap's values, `Intersect` drops
  any value that is a same-shape narrowing of another retained value (same
  object keys at every level, a subset of its array elements, numbers no
  larger, false where the other is true, equal strings). Of two values that
  narrow each other the first is kept. This removes the `{"tools":[]}`
  siblings that an array lim added on every re-application, so
  `Intersect(Intersect(m, lim), lim) == Intersect(m, lim)`. The rule is in
  the package comment.
- The relation is stricter than the fuzz harness's `narrows`: a value with
  fewer object keys is never dropped in favour of one with more keys, since
  a missing key may mean "unconstrained" to the application. That keeps the
  change from narrowing anything that was not a cross-alternative artifact.
- `internal/caps/fuzz_intersect_test.go`: the `TW_FUZZ_STRICT` gate on the
  idempotence check is gone; the harness always asserts it.
- `internal/caps/caps_test.go`: cases for the drop rule, for "fewer keys is
  not dropped", and `TestIntersectIdempotent` (the FZ-05 seed).

## Commands run

- `TW_FUZZ_STRICT=1 go test -run '^FuzzIntersect$' ./internal/caps/`: ok
- `TW_FUZZ_STRICT=1 go test -run '^FuzzIntersect$' -fuzz='^FuzzIntersect$' -fuzztime=60s ./internal/caps/`: PASS (1.65M execs)
- `go test ./internal/caps/`: ok
- `make lint test` (after merging origin/master, already up to date): lint
  passed; `internal/caps` and `netd` ok. `cmd/tw`, `mgmt`, `hostd` and
  `hostd/gen` hit the 20m package timeout / client timeouts
  (`context deadline exceeded`) with the machine at load average 120-190
  from other agents' runs; none of those packages import `internal/caps`
  (only `netd/ingress.go` does). CI is the authority for them.
- `make e2e-placement`:
  First run: TestUpJoinHermetic, TestSmartPlacementHermetic,
  TestR2MoveBetweenHosts passed; TestD1SurvivesRestartAndMove failed with
  "mgmt did not start" (startup timeout under load). Rerun alone
  (`go test -tags e2eplacement -count=1 -run '^TestD1SurvivesRestartAndMove$' ./e2e/placement/...`): ok.
