Last update: 2026-12-13 13:30 PT. Heartbeat, reaper and purge state in their own files (#911); lint, test and the suites pass.

# arch-seams-911: seams in mgmt.Mgmt and hostd.Host

Branch `arch-seams-911`, issue #911 (audit 2026-12, architecture §5.3
item 1). The maintainer decided: do the moves in one PR, and skip the
lock split for `Host`'s object and workload maps until a profile shows
contention. There is one commit per move, so each reviews with
`git show --color-moved=dimmed-zebra`.

## What moved where

- **mgmt heartbeat** (`1d1c828a`): `HeartbeatLease`, `HeartbeatResponse`,
  `Heartbeat`, `HostReport`, `ReportHostStatus` and `resolveLease` moved
  from `mgmt/service.go` to `mgmt/heartbeat.go`, next to the batched store
  calls from #898. It's a pure move. The only other edits are two imports
  and heartbeat.go's header comment, which said ReportHostStatus was in
  service.go. Under `--color-moved`, 4 lines aren't moves.
- **mgmt reaper**: already on master. #899/#902 (`5d233e65`) moved `Reap`
  and the tick body (now `reaperLoop` and `reapTick`) to `mgmt/reaper.go`
  whole. `service.go` keeps `go m.reaperLoop()` in `Start`,
  `m.releaseReapLease()` in `Close`, and the config and struct fields.
  This branch has no commit for it.
- **hostd heartbeat** (`26088105`): `loop`, `tick`, `heartbeat` and
  `heartbeatRequest` moved from `hostd/host.go` to the new
  `hostd/heartbeat.go`, a pure move that takes the `sort` import along.
  `TestPanicGuardRoster` lists its never-guarded roots by file, so its
  `heartbeat` entry moved from `host.go` to `heartbeat.go`. 15 lines aren't
  moves: the new file's header, the import and the roster.
- **hostd purger** (`a715438a`): the new `hostd/purge.go`. `purger` is one
  `Host` field (`purge`) with its own mutex. It owns what `tenantPurge`,
  `workloadPurge` and `statusUnassigned` held. This one isn't a pure move;
  see below.
- **docs** (`1c5816b1`): the platform-stores note (T.18) now points at
  `hostd/heartbeat.go` for the fence check `time.Since(h.lastHB) >
  FenceAfter`, which moved with `tick`.

## The purger

- Every access goes through its methods: `startTenantPurges`,
  `endTenantPurge` and `purgedTenants`, the same three for workloads, and
  `setUnassigned` / `unassigned`. Nothing outside `purge.go` touches the
  fields.
- Lock order: `h.mu`, then `purger.mu`. `purger.mu` is a leaf lock: a
  purger method takes no other lock, calls nothing in `Host` and doesn't
  block. The comment on `purger` says so.
- Nothing stays under `h.mu`. I checked every critical section that
  touches the three fields:
  - `tenantPurge` and `workloadPurge` were never under `h.mu`. Each had its
    own mutex, which `purger.mu` replaces. No critical section reads them
    together with objects, workloads or tenants. `purgeTenant` and
    `purgeWorkload` change those under `h.mu` without reading the books.
  - `statusUnassigned` was under `h.mu`. `setStatusUnassigned` computes it
    from `h.workloads` and still stores it in that same `h.mu` hold. It
    takes `purger.mu` inside `h.mu`, which the lock order allows, so two
    syncs can't store their sets out of order. `dropStatusUnassigned` read
    the set alone, to filter a status built in an earlier `h.mu` hold
    (`http.go`), so it now takes only `purger.mu`.
- One lock-scope change: `purgeTenants` and `purgeWorkloads` used to hold
  the purge state's mutex while they started the purge goroutines. Now
  `startTenantPurges` marks the purges running and returns them, and the
  goroutines start after the lock is released. Each records its end with
  `endTenantPurge`. The same purges start and the same results are
  recorded.
- `tenantPurgeState` and `workloadPurgeState` were the same code over
  different keys. They're now one generic `purgeSet[K]`.
- `TestPurgerConcurrent` (`hostd/purge_internal_test.go`) uses the books
  from several goroutines. I checked that it catches a missing lock: with
  the lock removed from `unassigned`, `-race` reports a DATA RACE and the
  test fails.
- Not moved: `doStoragePurge` and `doStorageGC` (#834, added after the
  audit) follow the same pattern, each with its own leaf mutex. They're
  outside this issue's scope.

## Numbers

`git diff --stat origin/master` at `8322c027`, without this file:

```
 docs/design/notes/platform-stores-off-mgmt.md |   2 +-
 hostd/heartbeat.go                            | 128 +++++++++++++++++++++
 hostd/host.go                                 | 132 +---------------------
 hostd/panicguard_roster_test.go               |   3 +-
 hostd/purge.go                                | 157 ++++++++++++++++++++++++++
 hostd/purge_internal_test.go                  |  46 ++++++++
 hostd/statusunassigned.go                     |   6 +-
 hostd/tenantpurge.go                          |  50 +-------
 hostd/tenantpurge_test.go                     |   6 +-
 hostd/workloadpurge.go                        |  50 +-------
 hostd/workloadpurge_test.go                   |   8 +-
 mgmt/heartbeat.go                             | 129 ++++++++++++++++++++-
 mgmt/service.go                               | 125 --------------------
 13 files changed, 479 insertions(+), 363 deletions(-)
```

`mgmt/service.go` went from 3512 to 3387 lines, and `hostd/host.go` from 984
to 860.

`h.mu.Lock()` sites in hostd (`git grep -c 'h\.mu\.Lock()' -- 'hostd/*.go'
':!*_test.go'`, summed): 132 on master when this started (`0c62717d`). #1108
has since added one in `fencedrain.go`, so master (`8322c027`) has 133 and
this branch has 132. The purger removes one site, `dropStatusUnassigned`'s.
The issue hoped for under 120 after the purge extraction, and this doesn't
get there. The purge books already had their own mutexes, and
`setStatusUnassigned` still needs `h.mu` to read `h.workloads`. The other
sites guard the object and workload maps, which is the lock split the
decision skips.

## Tests

On the final merge with master `8322c027` (`562101b9`):

- `make lint`: ok (1m44s).
- `make test`: ok (4m22s; 78 Go packages ok, `mgmt` and `hostd` under
  `-race`; JS suites 0 failures).
- `go test -race -count=1 ./hostd/`: ok (243s).
- `make e2e-placement`: ok (4/4 tests, 42s).
- `make changes-check`: ok, no upgrade-relevant paths, so no fragment.

On the first merge with master `c02f6563` (`1c5816b1`):

- `make lint`, `make test`, `go test -race -count=1 ./hostd/` (218s),
  `make e2e-placement` (4/4): all ok.
- `make e2e-multimgmt` (Docker, `TW_MM_SEED=1`): ok, 28/28 tests, 22m55s.
  I didn't rerun it on the final merge. It runs only tw-mgmt, and no
  `mgmt` code changed between the two merges (master brought
  `hostd/fencedrain.go`, `hostd/workload.go`, netd's kill linger, and
  lint fixes in `e2e/multimgmt` test code).
