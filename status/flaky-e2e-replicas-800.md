# flaky-e2e-replicas-800

Issue #800: `TestE2EReplicas` (e2e-svc) fails at its scale-down step.

## What the remaining replica is doing

Reproduced 2 times in 29 runs on mini (14 runs of `TestE2EReplicas` alone, all
passing; 15 runs of `./e2e/svc/...`, 2 failing). With the new diagnostics:

- After scale-down, the client's netmap has **no** Service host: no peer
  carries the Service VIP in its AllowedIPs. In passing runs exactly one peer
  does (the replica it reaches).
- The remaining replica's hostd reports the Service advertised and healthy;
  the scaled-down replica withdrew it ("deployment stopped") and its node was
  deleted.
- So traffic doesn't go to the withdrawn replica, and keep-alives are not
  involved (the test uses a fresh connection per request). Control simply
  routes the Service nowhere. In the second failure the test kept probing:
  the first answer came 5 m 42 s after the scale-down, served by the
  remaining replica.
- Both failures took the same path: the replica stalled in the failover step
  was the remaining one (`rephello`). It withdrew on the failed probes,
  re-advertised about 5.5 s later after SIGCONT, and 0.6 s after that the
  other replica's node was deleted by the scale-down. When the stalled
  replica was `rephello--r2` (the one removed), scale-down always passed at
  once.

Not a test-expectation problem (one healthy, advertising host should answer
within 3 min) and not the withdrawal path in `hostd/service.go` (it withdrew
and re-advertised as documented). What's left is why control takes minutes
to route a Service to a host that re-advertised it seconds earlier once the
other host is gone; that needs a decision (see the issue comment).

## Changes

- `e2e/svc/replicas_test.go`: every wait logs each answer (run-length
  encoded: replica or error) and the client's Service host; on failure it logs
  each host's Service status, then keeps probing 3 more min to report if and
  when the Service recovers.

## Tests

- `go test -tags e2esvc -run 'TestE2EReplicas$' ./e2e/svc/` × 14: all pass.
- `go test -tags e2esvc ./e2e/svc/...` × 15: 13 pass, 2 fail at scale-down
  (above). Runs 6–10 passed 5 in a row.
- `make e2e-svc`: not completed. `TestRealServiceHTTPS` waits on a Let's
  Encrypt certificate for `ttest-tssvc`, which is rate-limited until
  2026-12-12 02:18 UTC (see status/e2e-acme-reuse-790.md); I stopped it and
  deleted the run's Service and two devices.
- `make lint`: ok. `make test` (mbp): ok.
