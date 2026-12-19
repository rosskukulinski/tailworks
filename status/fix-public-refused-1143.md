Last update: 2026-12-18. Public routes: only the serving deployment applies them (#1143). Done; PR open.

# fix-public-refused-1143

## Problem (confirmed)

`TestPublicHTTPSRequired` sometimes saw a `_public` object (`pending`) after
the v2 deploy (public routes, tailnet without HTTPS certificates) was refused
with `https_required`, while v1 (no public routes) kept serving.

Root cause: `syncAssignments` calls `applyPublic(w, a.Public)` for every
assignment that `wantDeploy` doesn't redeploy, and `applyPublic` gated only
on `w.isActive()`. `liveStatus` counts `starting`, so a sync that ran while
d2 was still deploying (between `wantDeploy` and the certificate check,
which waits for the workload node) passed the gate with d2's spec and
created the public node. Nothing removed it when d2 was then refused. On a
loaded machine the deploy takes longer, so a sync (every
`AssignmentsRefreshTicks` heartbeats, or on a push) is likelier to land in
the window.

Hypothesis check:

- (a) held, with a correction: the sync applied the refused deployment's
  spec, but through d2's own `starting` status, not v1's `active` one.
  After the refusal (`failed`), the gate stopped further node creation, but
  the sync still recorded d2's spec as the workload's public spec.
- Same family, found here: a failed deployment *without* public routes
  closed the serving deployment's public listener on the next sync (the
  `spec == nil` path ran before any status check).
- (b) refuted: after the refusal `w.deploymentID` stays d2 with status
  `failed` (`fail` doesn't restore it; only `activeDep` stays d1), so
  `wantDeploy` takes the "don't retry a failed deployment in a loop"
  branch. No redeploy, no extra certificate checks. The new test asserts it.
- mgmt keeps assigning d2; that is fine and needs no design change.

## Fix

`applyPublic(w, depID, spec)` applies nothing unless `depID` is the
deployment the workload serves (`w.activeDep`, new `workload.serves` in
`hostd/public.go`), checked under the workload's `applyMu`. The three
callers (the sync in `host.go`, and `deploy`/`deploySerial` in
`workload.go`, which call it after the switch to active) pass the
assignment's deployment ID: one-argument edits to the hotspots. A new
deployment applies its public routes once it is active, as before.

Release note: `changes/fix-public-refused-1143.md` (kind fix).

## Tests

- New `hostd/publicrefused_test.go`, with `SyncPublicNow` in
  `hostd/publicrefused_export_test.go` (one sync's decisions, run
  synchronously, returning how many deploys it started):
  - `TestPublicRefusedSync`: the certificate check blocks on its first
    call until the test has run a sync, so the sync lands while d2 is
    `starting`; then three syncs after the refusal. Asserts no `_public`
    object, no public spec reported, no redeploy of d2, no further
    certificate checks, v1 serving. Failed without the fix (the `_public`
    object, `pending`, exactly the issue's symptom).
  - `TestPublicFailedSyncKeepsIngress`: v1 serves public routes; d2 without
    them fails (`tailnet.https`, no certificates); after a sync v1's public
    status and listener are still there. Failed without the fix (public
    status nil).
- `TestPublicHTTPSRequired`: the public node's ready wait is 90 s (was
  60 s), commented as a real-process wait.

Commands run:

- `make lint test` (after merging origin/master): pass.
- `go test -count=20 -run 'TestPublicHTTPSRequired|TestPublicRefusedSync|TestPublicFailedSyncKeepsIngress' ./hostd`
  on the Mac: pass (34.5 s); in Lima `twd-dev` (git archive of the branch,
  16 × `yes > /dev/null`): pass (37.6 s).
- Both new tests with the `serves` guard removed: fail as described above.
- `make e2e-placement`: pass.

Not run: the credential/tailnet suites (`e2e-real`, `e2e-public`); the
change is hostd-internal and covered by the hermetic public suite.
