Last update: 2026-12-10 PT. Deflaked hostd TestContainerPolyfill StreamingStdinKill (#770) and InactivityTimeout (#772); test-only.

## Causes

- **StreamingStdinKill (#770)**: the fixture timed the stream with the
  Worker's `Date.now()` from after `exec()` resolved. On a loaded host
  `exec()` resolves well after the process has started, so part of the
  `sleep 1` has already gone by: a failure read "first after 2ms, total
  829ms". The coarse workerd clock adds to it. The fixture now uses a
  handshake instead of a clock: the process prints `first`, then blocks on
  `read`; the Worker writes stdin only after it has read `first` (with a
  20 s fallback so a buffered stdout fails rather than hangs) and reports
  `streamed`. Checked: a process that reads stdin before printing makes the
  subtest fail with `streamed:false`.
- **InactivityTimeout (#772)**: not a product bug. hostd marks the run
  stopped and closes `done`; the object's parked `monitor` op returns after
  that and only then sets `running = false`, so the object can still say
  `running: true` for one RPC's time after hostd's status says stopped.
  Cloudflare's `running` is likewise updated asynchronously. The subtest
  now polls `/f/i/running` with a 30 s deadline. Confirmed by adding a
  500 ms sleep in hostd's `monitor` reply: the old subtest fails every time
  with the #772 message; the new one passes.

## Tests

- Load: 36 `yes` on 18 cores plus 12 copies of the `-race` test binary
  at once, `-test.run 'TestContainerPolyfill$' -test.count=8`.
  Before: 94/96 passed, 2 StreamingStdinKill failures ("total 829ms",
  "total 946ms"). After: 96/96, twice (192/192).
- `make lint test`: pass (local, after merging origin/master).
