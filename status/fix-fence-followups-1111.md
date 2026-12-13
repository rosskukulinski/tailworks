Last update: 2026-12-13 PT. #1111: a killed node's tombstone or linger ends before h.mu on the paths that know the node first; a second end waits for the close under way (netd); dropStaleObject's kill lingers and leaves a node ID a newer object owns.

# fix-fence-followups-1111

Follow-ups to #1101 (PR #1108), issue #1111.

## Change

`startNodeLocked` runs netd's `Create` under `h.mu`. `Create` of an ID
whose old node a kill still keeps up (killLocal's tombstone, #364, or the
fence's linger, #1101) closes that node first, synchronously: about
200 ms, during which every hostd path that needs `h.mu` waits.

- `hostd/lingerend.go`: `endLinger(tenantID, netdID)` reads the tenant
  under `h.mu`, lets go, then calls netd's `EndLinger`.
- Each caller of `startNodeLocked`:

| Path | Tombstone or linger possible? | Now |
| --- | --- | --- |
| `create` (`objects.go`), new object | yes: a killLocal tombstone of the same ID, once mgmt has purged the identity and makes it again (#364) | `endLinger(o.NetdID)` before `h.mu` |
| `create`, existing non-live object | yes: a fenced node, when the deploy's entry-node ensure re-confirms it before `rejoinObjects`' `endLingers` runs | the same call (same ID). An object on a pool node has the pool node's ID, known only under `h.mu`: backstop |
| `reconfirm`'s fallback (`objectreconfirm.go`, mgmt unreachable) | yes: a fenced node | `endLinger(old.NetdID)` before `h.mu` |
| `applyPublic`'s restart (`public.go`) | yes, when the public node wasn't live (fenced) and a sync's applyPublic runs while the deploy is starting | `t.reg.EndLinger(po.NetdID)` in the not-live branch (a live one's kill closes it at once) |
| `ensure`'s restart of a non-live object (`objects.go`) | yes (a fenced node, already re-confirmed for the deployment) | backstop: ensure learns the object only under `h.mu` |
| `retryNode` (`objects.go`) | only if the node was restarted and fenced while the retry waited | backstop: only the check under `h.mu` says whether it starts at all; ending the linger before it would cut a fenced node's linger short while its workload is away |
| `rejoinLocked` (`rejoinreconfirm.go`) | no: `rejoinObjects` ends the lingers of exactly these objects (`endLingers`) right before it takes `h.mu`, and deploy holds `deployMu`, so no fence comes between | unchanged |
| `onNodeRejected` (`noderejected.go`) | no: netd already failed and closed the node (`rejectReady`, state failed), and `EndLinger` acts only on a killed node | unchanged |

`Create`'s own early end stays the backstop everywhere.

- `netd/tombstone_end.go`: a second end of the same tombstone used to
  return at once while the first still closed the node (`now` cleared
  `end` before it ran it). With ends outside `h.mu` on more paths, the
  backstop in `Create` under `h.mu` can be that second caller: it went on
  and started the new node on the dir the old one still ran on, and a
  tombstone's end then removed the new node's state. `end` now stays set
  and runs once (its `sync.Once`), so every caller returns once the node
  is closed. Before this branch the same race was there between #1108's
  `endLingers` and a `Create` under `h.mu`; moving more ends out of the
  lock added the other order (an end outside `h.mu` first, then
  `rejoinLocked` or `retryNode` creating the node under it).

- `dropStaleObject` kills a live node with `Linger: fenceLinger`, as the
  fence does. Checked that the linger can't touch the new object's
  state: reconfirm reaches `dropStaleObject` when mgmt answered with
  another object ID than old's (mgmt derives IDs from the identity, so in
  practice after its ID secret changed). mgmt's object IDs end in an HMAC
  of the identity, and `netdIDFor` keeps that part, so another object ID
  is another node ID and state dir; a new object on a pool node has the
  pool node's own ID. The one way the new object can share old's ID now
  has a guard (next item). Kills that delete the device are unchanged.

- `dropStaleObject` no longer touches a node ID that a newer object owns.
  This bug is older than this branch:
  - Reconfirm runs only for a non-live object. But `retryNode`, which
    doesn't check `h.creating`, can restart old's node during the
    reconfirm.
  - If old is then killed and mgmt makes the identity again under the same
    ID, `create` replaces old with a newer object on the same node ID.
  - `killLocal` leaves `o.live` set, so `dropStaleObject(old)` took its
    live branch. It killed the newer object's node by that ID and removed
    its state dir.

  The fix: `dropStaleObject` reads `h.byNetd` under the same `h.mu` hold
  as `live`. When another object owns the node ID, it calls netd for
  neither the `Kill` nor `RemoveState`, and logs at Info.

## Tests

New tests:

- `TestTombstoneEndsOutsideHostLock` (`hostd/lingerend_internal_test.go`):
  kills an object with a tombstone and creates it again under the same ID
  within the window. The test holds the old node's close open for 4 s
  (tsnet's Close waits for an open LocalAPI stream) while another
  goroutine keeps calling `objectsOf`, which takes `h.mu`. The bound under
  test is that this goroutine waits at most `hold/2`.
  - Without the `create` change it fails: "another h.mu user waited
    4.311930916s while the old node closed (held 4s)".
  - With it, `h.mu` waits 59 µs to 5 ms.
- `TestDropStaleObjectResetsCallerAfterLostRST` (same file): an open
  kept-alive connection to a live node, and the client loses every RST
  from that node for 500 ms (`LoseRSTs`).
  - Without the linger it fails: "not reset within 30 s (1 RSTs from it
    lost): ... i/o timeout".
  - With it, the caller is reset 0.62 to 0.68 s after the kill (12 or 13
    RSTs lost).
- `TestDropStaleObjectLeavesNewerNodeOfSameID` (`hostd/lingerend_internal_test.go`):
  `killLocal` leaves old live and killed. Creating the identity again
  under the same ID replaces old with a newer object (`h.objects` and
  `h.byNetd` point at it) on a live node. Then the test calls
  `dropStaleObject(old)`. The newer object's node must still be ready,
  with its state dir in place.
  - Without the guard it fails: "dropStaleObject(old) reached the newer
    object's node: killed".
- `TestEndLingerWaitsForCloseUnderWay` (`netd/tombstone_end_wait_test.go`):
  holds a killed node's close open and ends the tombstone from `EndLinger`
  and `Create` at once. Neither may return before the close.
  - Without the netd change it fails: "Create returned while the other
    call still closed the old node".

Commands, on `bd834f65` (which includes `origin/master` at `8322c027`):

- `go test -race -count=1 ./hostd/ ./netd/ -run 'Fence|Kill|Tombstone|Stale|Linger'`:
  ok (hostd 10.8 s, netd 19.7 s). 31 tests passed, none skipped (after
  `make deps`: without workerd, the fence tests skip).
- `go test -race -count=3` of each new test: 3/3 each. Before the last
  two commits, the two hostd tests also passed `-count=5`.
- `go test -race -count=1 ./hostd/ -run 'Reconfirm|Rejoin|Public|Pool|Rejected|Retry'`:
  ok, before the netd commit. `make test` covers them since.
- `make lint test`: exit 0. The lint steps passed: api, compat,
  changes-check, vet, staticcheck, govulncheck and secrets. 80 Go packages
  passed (hostd 247 s, netd 103 s, cmd/tw 129 s), with no FAIL, and the js
  tests passed. Before this run, a lint run had failed on staticcheck
  SA2001 (an empty critical section in the first version of the
  tombstone test's probe); that is fixed.
- `make e2e-placement`: ok, 74 s. `TestD1SurvivesRestartAndMove`,
  `TestUpJoinHermetic`, `TestSmartPlacementHermetic` and
  `TestR2MoveBetweenHosts` passed.
- `make changes-check`: "ok (no upgrade-relevant paths changed)", so the
  branch has no `changes/` fragment.

After the guard commit (`cd936524`), `origin/master` had not moved, so
there was nothing to merge:

- `go test -race -count=1 ./hostd/ ./netd/ -run 'Fence|Kill|Tombstone|Stale|Linger'`:
  ok (hostd 12.9 s, netd 19.9 s). 32 tests passed, none skipped.
- `go test -race -count=3 -run TestDropStaleObjectLeavesNewerNodeOfSameID ./hostd/`:
  3/3.
- `go test -race -count=1 ./hostd/ -run 'Reconfirm|Rejoin|Purge|Public|Pool|Rejected|Retry'`:
  ok. This includes every reconfirm test that reaches `dropStaleObject`
  (`TestReconfirmPurgedObject`, `TestRejoinReconfirmPurged`, ...).
- `make lint`: exit 0.
- `go test -race -count=1 ./hostd/` (the whole package): ok, 226 s.

Skipped: none of AGENTS.md's other suites apply. mgmt is unchanged, and
nothing is upgrade-relevant.
