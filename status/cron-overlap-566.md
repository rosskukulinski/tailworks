Last update: 2026-11-29 PT. #566 decided as option 2 (document it): no-overlap of cron runs holds per host.

## What changed

- `docs/cron-triggers.md` "Delivery": "No overlap" is now "No overlap on a
  host", and the "Known gap" paragraph is now "Across a takeover, runs of a
  stateless workload can overlap": why (the heartbeat rule stops starts, not
  in-flight runs; stateless isn't fenced), how long (the old run's length, up
  to the 15-minute limit), why it's deliberate (long jobs survive a mgmt
  outage), and what to use instead (stateful workload, lock, idempotency).
- `docs/COMPAT.md` cron row links that section.
- `e2e/dataplane` C2 keeps noting (not failing) a stateless overlap across a
  takeover, now labelled "documented (#566)"; LOOP.md's C2 row says so, and
  ledger C-F1 is DOCUMENTED.
- No hostd or mgmt code change.

## Tests

- `go test -tags e2edataplane -count=1 -run TestCronCheckers ./e2e/dataplane/`: ok
- Merged `origin/master` (with #676). `make lint`: ok. `make changes-check`: ok (no upgrade-relevant paths).
- `make test` (on mbp via mbp-test.sh): all pass except `hostd:TestTelemetry/ExceptionAndNoQueryString` (`/hi: 503`), unrelated (no hostd change); `go test -race -run 'TestTelemetry$' ./hostd/` passes twice locally.
- Skipped: `make e2e-dataplane-cron` (long chaos run; the change is only C2's note label, covered by `TestCronCheckers`). No mgmt change, so no `test-pg` / `e2e-multimgmt`.
