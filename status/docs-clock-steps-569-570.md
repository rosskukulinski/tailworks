Last update: 2026-11-29 PT. #569 and #570 documented (maintainer decisions: #569 option 1, #570 "just document").

## What changed

- `docs/locks.md` "Failure modes", "Clocks": a forward step of the lock
  host's clock ends a live holder's lease early (two holders in one epoch,
  measured twice in a 2-minute `skew` run); the fencing token protects the
  resource. A backward step of S keeps a lock held for up to S past its TTL
  (fails closed). Operator advice: NTP that slews, check the token at the
  resource.
- `docs/COMPAT.md`: Alarms row's "Different from Cloudflare" cell, and a new
  "Alarms and wall-clock steps" paragraph (`#alarm-clock-steps`) with the
  measured workerd behaviour (DO `Date.now()` held, alarm delayed by about
  the step, later forward steps don't help) and what reaches it.
- `docs/kv.md` "Expiry": the journal delete runs on an alarm, so a backward
  step delays it; reads unaffected.
- `e2e/dataplane`: LEDGER F5/F6 verdicts now DOCUMENTED (decided), LOOP.md
  D2 and the D2 note string cite docs/locks.md. No check changed: the
  forward-step overlap was already a note and every other overlap still fails.

## Tests

- `make lint`: pass.
- `make test-docs`: pass.
- `go test -tags e2edataplane -run 'TestCheckers|TestCronCheckers' ./e2e/dataplane/`: pass.
- `make test` (offloaded with mbp-test.sh): pass.
