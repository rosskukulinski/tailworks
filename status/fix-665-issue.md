Last update: 2026-11-29 05:20 PT. #665 fixed: cron checkers C3/C5 after a clock-forward fault near the end of the run.

## #665: e2e-dataplane-cron C3/C5 misfire after clock-forward

Nightly 2026-11-29 (seed 20261129) failed C3 and C5 after a +1m59s
clock-forward on h1 that ended ~2 minutes before the watch window closed.
The scheduler was right; the checkers were wrong. Test-only fix:

- `faultEv.Offset` records the clock step (set by `clockStep` through
  `nemesis.offset`). `clockOffset` falls back to parsing `Detail`, so older
  histories replay correctly.
- `faultCovering` widens a clock-forward window to `End + offset` (+ grace):
  the host decided the minutes up to there early.
- C3's `inFlight` compares the run's last report with `dueAt(m)`, the true
  time the hosts' clock read minute `m`, instead of the scheduled minute.
- C5 watches until two minute boundaries past `max(healed, End + offset)`.
- `TestCronCheckers`: "clock-forward at the end of the run" (fails on the
  old checkers, passes now) and "skipped minute after a clock-forward"
  (a miss past the widened window still fails C3).

### Tests

- `TW_DP_REPLAY=<nightly 46242538786 artifact> go test -tags e2edataplane -run TestReplayCron ./e2e/dataplane/`:
  C3 failed (6 skipped otherwise) before, passes after.
- `TW_DP_SCENARIO=cron TW_DP_SEED=20261129 make e2e-dataplane-cron`: pass
  (same fault sequence; C1–C5, A1 all ✓).
- `make lint`, `make test`: pass.
