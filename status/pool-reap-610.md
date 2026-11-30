Last update: 2026-11-29 PT. mgmt's reaper kills pool nodes that never joined (#610).

## What

A pool node (ADR-031) minted just before its host crashed stayed `minted`
in mgmt forever: hostd hadn't saved it, and its random name is never asked
for again. It held a minted key in custody and counted against the tenant's
`maxObjects`.

The maintainer chose option 1. `Mgmt.Reap` now also kills a `_pool` object
that is still `pending` or `minted` 10 minutes (`poolJoinDeadline`) after its
creation, with reason `pool_unjoined`. The kill revokes its unused key and
wipes the custody copy, as for any object killed before joining. The logic
is in `mgmt/poolreap.go`. `mgmt/service.go` only gets one call in `Reap`.
ADR-031 §7 notes the rule.

## Tests

- `go test ./mgmt/ -run 'TestPoolReap'`: `TestPoolReapUnjoined` (store clock
  via `SetClock`: nothing is reaped at 9 min; at 11 min only the orphan goes,
  its key is revoked, and a joined pool node and an ordinary minted object
  stay live) and `TestPoolReapReason`. The first fails without the fix.
- `make lint`: ok. `make test` (mbp runner): ok. `make test-pg`: ok.
- `make e2e-multimgmt`: ok, all 25 scenarios. The first attempt collided with a concurrent run on the shared Postgres, so I reran it.
