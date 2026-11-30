Last update: 2026-11-29 18:00 PT. #565 (a move back starts empty) and #577 (a deploy again after undeploy revives the Durable Objects, storage kept) implemented.

## Decisions (from the issues)

- #565: option (b), start empty. #577: "Both option A": a deploy again after
  `tw undeploy` (and a preview deployed again after `tw promote`) keeps its
  storage and clears the kill markers. The two agree once "the lease went to
  another host" is the line: a move back follows another host's run, so the
  local copy is stale; a deploy again after an undeploy on the same host
  never had another holder, so its copy is the newest.

## What changed

- mgmt: `leases` gets `last_holder` and `since_epoch`
  (`mgmt/migrations/202611291200_lease_since.sql`, `mgmt/leasesince.go`).
  Acquire/move to the last holder keeps `since_epoch`; another holder starts
  a new run. Assignments carry it as `leaseSince` (`api/openapi.yaml`).
- hostd `dostorage.go`: before starting workerd, a deploy discards
  `<w>/do` and `do.img` when `do.epoch` (the epoch it last started the
  workload at) is below `leaseSince`, with the workload's pending approvals.
  Storage without `do.epoch`, or `leaseSince` 0 (older mgmt), is kept.
  `refreshEpoch` no longer raises a copy's epoch past a run that went to
  another host (readyretry.go).
- mgmt `approvalsmoved.go`: `tw approvals` lists a pending approval only from
  the workload's lease holder.
- #577: `platform.js` (facet hosts) and `runtime.ts` / `tw-rt.js` (plain DOs)
  ask hostd (a fresh `ensure`) before answering `killed` from the stored
  marker, and clear it when hostd vouches for the object. hostd
  `undeployrevive.go`: a deploy that recreates a killed entry node forgets the
  workload's other tombstones (quick undeploy + deploy between two syncs).
- Docs: locks.md, approvals.md (Moves), hosts.md, errors.md `killed`,
  COMPAT.md do-storage row, ADR-048 point 2. Ledgers: dataplane deploys F4
  and workflows FW2 fixed; `known_deploys_test.go` has no open entry; W4 now
  fails resumptions after a move back and stale pending approvals; W5 counts
  instances a move back discarded as gone.

## Tests run

- `make lint`: ok. `make test` (mbp): ok.
- `make test-pg`: ok (`TestLeaseSince` on SQLite and Postgres).
- `make e2e-placement`: ok; `TestD1SurvivesRestartAndMove` now moves back to
  h1 and checks the old DO storage is gone (fails without the fix).
- `cmd/tw:TestCLIEndToEnd`: redeploy after undeploy calls the agent object
  before and after; 2 calls after (fails with 410 killed without the fix).
- `hostd:TestDOStorageMoveBack`, `hostd:TestRedeployForgetsUndeployTombstones`,
  `hostd/gen:TestCtxAbortRecreates/KillStaysDead` (revives after the kill is
  forgotten), `js/packages/tailnet` killrpc tests.
- `e2e/dataplane` `TestDataplaneWorkflows` workflows-move seeds 11 and 3: all
  W1–W5 pass, 0 resumed after a move back, 0 stale listed approvals.

## Not covered / follow-ups

- `rejoinObjects` still restarts non-live object nodes without re-confirming
  (coordinator's follow-up from #593); this branch doesn't change that.
- Storage written before this release has no `do.epoch` and resumes once on
  a move back.
- The Node runtime's data dir (`<w>/node`) is not discarded (not DO storage).
- Deploys loop (`deploys-hosts` seed 1, F4) not rerun.
