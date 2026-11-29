Last update: 2026-11-29 PT. Virtual time for in-memory timing tests; mgmt testEnv keeps fake hosts live (#661).

# prime-dingo: tests and time

Most flaky-test issues were a wall-clock bound missed on a loaded runner.
This branch removes two sources of them and records the convention in
`AGENTS.md` ("Tests and time").

## What changed

- `testing/synctest` (virtual time) for in-memory tests that used sleeps
  and wall-clock bounds: `TestDBClockExtrapolates` (was 50–500 ms, now
  exactly 50 ms), `TestHoldEgress`, `TestTeardownGate`,
  `TestJoinSlotsOrder`, wallclock `TestFollow`. `synctest.Wait()` replaces
  "sleep so the goroutine is waiting".
- mgmt: `newTestEnvWith` and `newRegEnv` run `keepStoreHostsLive`, which
  moves registered hosts' `last_seen` forward to the real time every
  `HostLeaseTTL/10`. Pending hosts (`last_seen` 0) are left alone; a test
  that moves the store clock (`SetClock`) still sees hosts go stale.
  `TestMigrateStoreCopy` stops it before comparing host rows
  (`testEnv.stopHostsLive`). The three per-test `keepHostsLive` calls are
  gone. Fixes #661 and the rest of its class.

## How the mgmt fix was checked

`HostLeaseTTL` cut to 5 ms locally (not committed): ~70 mgmt tests failed
with `no_host` "not live", including the five in #661. With the helper and
a 300 ms TTL, all of `./mgmt` passes. The sweep also caught two mistakes in
the first version of the helper (pending hosts made live; store-copy row
compare), which would have flaked at the real TTL.

## Tests

- `make lint test`: pass (macOS, after merging origin/master).
- `make test-pg`: pass.
- `go test -race -count=50` of each converted synctest test: pass.
- `go test -count=1 ./mgmt/` with `HostLeaseTTL` = 300 ms: pass.

## Not done

- synctest doesn't fit tests that use `httptest`, the mgmt `testEnv`
  (unix socket) or workerd: virtual time can't advance while a goroutine
  waits on a real socket. #653 (fence closes WebSockets within 300 ms) is
  a real-process bound and stays as it is.
- #429 (netd 12 s early answer) is `needs-decision`; #657 (I3 violated in
  a rolling restart) looks like a possible real double mint, not timing,
  and should be triaged separately.
