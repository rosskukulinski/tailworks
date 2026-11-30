Last update: 2026-11-29 PT. #684: a deploy's rejoin re-confirms saved objects with mgmt.

# rejoin-reconfirm-684

Follow-up to #593 / #683 (`status/ensure-reconfirm-593.md`).

## Finding

#686 (#565/#577) does not close the gap. Its undeploy revival
(`hostd/undeployrevive.go`) handles the lease holder's killed tombstones; a
host the workload had moved away from keeps non-live, non-terminal objects,
and `rejoinObjects` restarted their nodes (Durable Object class nodes) from
saved state without asking mgmt. After the undeploy mgmt had purged them, so
the node's ready report got `not_found`, and the next `ensure` found the
node live and never re-confirmed. `TestRedeployAfterUndeployDONode` fails on
master (mgmt lists no Pin "p" after the redeploy) and passes with the fix.

## Built

- `hostd/rejoinreconfirm.go`: `rejoinObjects` registers a re-confirm for each
  saved object due one for the deployment and runs them through `reconfirm`
  (objectreconfirm.go): same bound (once per object per deployment), same
  fail-static fallback, at most 8 calls in flight. An ensure already in
  flight for the identity decides for it. Pool nodes rejoin as before. A
  spawn is re-confirmed with its parent's ID; mgmt's refusal leaves the node
  stopped (logged).
- `hostd/rejoinreconfirm_internal_test.go`: purged (replaced, entry node not
  asked again), same (kept, asked once per deployment across rejoin and
  ensure), mgmt 503 / unreachable (kept).
- `e2e/dataplane/redeploy_test.go`: `TestRedeployAfterUndeployDONode`, with
  the shared setup factored out of `TestRedeployAfterUndeploy`.

## Tests

- `go test ./hostd/ -run 'TestRejoinReconfirm|TestReconfirm' -count=5 -race`: ok
  (the new tests fail without the `workload.go` change).
- `go test -tags e2edataplane -run TestRedeployAfterUndeploy ./e2e/dataplane/`:
  both pass (the DO-node one fails without the fix).
- `make lint`: ok. `make test` (mbp): one failure, `cmd/tw`
  `TestCLISingleProcess` (56 s under load); `go test ./cmd/tw/` locally: ok.
- `make e2e-placement`: `TestR2MoveBetweenHosts` fails, also with this
  change reverted: it expects the deleted multipart blob gone within 10 s,
  and master's fbe52765 now deletes superseded blobs after a 10 min grace.
  Not this branch's.
- `make e2e-dataplane-routing` (routing scenario, default seed, 4m): PASS.
