# ensure-reconfirm-593

Issue #593: a workload redeployed after an undeploy onto a host that once
held it never got ready (the host rejoined an entry node mgmt had purged).

## Change

- `hostd/objectreconfirm.go` (new): before `ensure` restarts a non-live
  local object, it asks mgmt (`CreateObject` for the identity), once per
  deployment. Same ID: restart from saved state, as before. New ID (mgmt
  purged the old one): the stale local object is forgotten and its node
  state removed. No answer or a 5xx: restart from local state (fail-static).
  A 4xx (killed, lease_lost) is returned, as for a new object.
- `hostd/objects.go`: the call in `ensure`, and an `object.reconfirmedFor`
  field. Live objects never make the call.
- `TestRedeployAfterUndeploy` un-skipped; unit tests in
  `hostd/objectreconfirm_internal_test.go`.

## Not covered

`rejoinObjects` (deploy) still restarts a workload's other non-live
objects (Durable Object class nodes) without asking mgmt; after an undeploy
those may be stale too. The entry object goes through `ensure` first, which
is what #593 is about.

## Tests (2026-11-29)

- `make lint`: ok
- `make test` (mbp-test.sh): ok
- `make e2e-placement`: ok
- `make e2e-dataplane-routing`: ok (TestRouting 320 s)
- `go test -tags e2edataplane -run TestRedeployAfterUndeploy ./e2e/dataplane/`:
  pass (17 s); fails without the fix (endpoint pending, 136 s)
- `go test -race -run TestReconfirm ./hostd/`: ok
