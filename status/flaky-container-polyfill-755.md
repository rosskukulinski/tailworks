Last update: 2026-12-10 09:00 PT. Deflaked hostd TestContainerPolyfill (#755); test-only.

## Causes

- **MonitorAndRestart**: the test called `start()` and `monitor()` as two
  requests. When the second one arrived after the 0.5 s entrypoint had
  exited (and the polyfill's background watch had seen the exit),
  `monitor()` threw "the container is not running, consider calling
  start()". Cloudflare does the same, so this is a test race, not a product
  bug. Confirmed by adding a 1.5 s sleep between the two calls: that fails
  every time with that error. The fixture (`hostd/testdata/apps/ctr`) gains a
  `startMonitor` op that calls both in one request, as the Container class
  does.
- **PlainMode**: it read `procs.Specs[len-1]` as PBox q's spec. But
  DestroyThenStart's `/f/t/startTwice` leaves Box t's container booting in
  the background (`start()` returns at once). On a loaded host, t's boot
  (instance type `lite`) could land after q's, which fails the
  "basic instance shape" check. This is inferred from the code: it wasn't
  reproduced. DestroyThenStart now waits for t to be running.
- `waitState`'s deadline goes from 10 s to 30 s. It polls, so a pass costs
  no extra time.

## Tests

- Before the fix: `go test -race -run TestContainerPolyfill -count=20` with
  2x `yes` per core (36 on 18 cores) passed 20/20. The race didn't show up
  without the injected delay.
- After the fix: the same run passes 20/20. Four copies run at once
  (`-count=10` each) under the same load pass 40/40.
- `make lint test`: pass (local, after merging origin/master at 9d1a41df).
