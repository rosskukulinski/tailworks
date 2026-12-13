Last update: 2026-12-12 19:01 PT. Issue #900 (audit A-05): the platform's timing relations are listed in one table and asserted by one test.

# Timing relations (issue #900)

Branch `arch-timing-relations`. Source: `security/audit-2026-12/architecture.md`
draft A-05 and issue #900.

## What's built

- `mgmt/timing_test.go`: `TestTimingRelations`, in package `mgmt`, imports
  `hostd` (neither package depends on the other, so no cycle; hostd adds 14
  packages to mgmt's test build). It asserts, each with a message naming
  both constants:
  - `hostd.DefaultFenceAfter ≤ hostd.MaxFenceAfter`
  - `hostd.DefaultFenceAfter + mgmt.FenceMargin < mgmt.NamespaceLeaseTTL`
  - `hostd.MaxFenceAfter + mgmt.FenceMargin ≤ mgmt.NamespaceLeaseTTL`
  - `3 × hostd.DefaultHeartbeat ≤ mgmt.HostLeaseTTL` (k = 3: one or two lost
    heartbeats don't make a host dead to placement; the pre-#489 3 s
    heartbeat met the same bound)
  - `mgmt.HostLeaseTTL < mgmt.NamespaceLeaseTTL` (`leaseHeldError`'s 409
    relies on it)
  - `2 × mgmt.DefaultReapInterval < mgmt.ReplicaLiveTTL`
  - `mgmt.dbClockSyncEvery < mgmt.MaxClockSyncAge`
  - `mgmt.KeyExpiry > mgmt.credentialMinLife`
  - `mgmt.WarmKeyTakeMargin > mgmt.credentialMinLife`
  - `mgmt.DefaultWarmKeyTTL ≥ 2 × (mgmt.WarmKeyTakeMargin + mgmt.warmKeySafety)`
    (`mgmt.New`'s own check, applied to the default)
  - `mgmt.DefaultDeviceDeleteDelay < hostd.DefaultKillTombstone`
- `mgmt/timing.go`: the three values that had no name. `FenceMargin` (5 s,
  was a literal in `hostd/fence_test.go` and a comment), `DefaultReapInterval`
  (10 s, was a literal in `mgmt.New` and a second copy in `internal/mgmtd`,
  which now aliases it) and `credentialMinLife` (15 s, was a literal in
  `mintOne` and `adoptWarmKey`). No value changed.
- ADR-028 gains a "Timing relations" table: constant, file, value, the
  inequality, why. `mgmt/dofailover.go`'s interval and `MaxClockOffset` are
  listed with "no partner" so nobody looks for one.
- Each constant's doc comment names its relation and the test. The
  hotspot files (`hostd/host.go`, `mgmt/service.go`) got one-line edits only:
  a comment fix and the two literals replaced by their names.
- `hostd:TestFenceBelowLease` keeps its `New` behaviour checks (default
  applied, above-max refused) and no longer repeats the lease relation;
  `cmd/tw-mgmt:TestMgmtHelpTiming` keeps its spelled-out-help check and no
  longer repeats the tombstone relation. `docs/locks.md` points at the new
  test.

## Findings

- Every relation the issue lists holds today; nothing was skipped.
- A hung heartbeat (mgmt blackholed, the 10 s request timeout in
  `hostd.tick`) delays tick's fence check by up to 10 s, more than
  `FenceMargin`. It doesn't break the fence/lease relation: the stall gate
  (`hostd/stallfence.go`, #501) refuses a stateful workload's ingress and
  egress at exactly `FenceAfter` after the last successful heartbeat left,
  so only the undeploy is late. The ADR row says so.

## Tests

```
go test -count=1 -run TestTimingRelations -v ./mgmt/      # PASS
# mutation checks (file restored after each):
#   NamespaceLeaseTTL 45 s → 40 s: FAIL "hostd.MaxFenceAfter 40s + mgmt.FenceMargin 5s must be ≤ mgmt.NamespaceLeaseTTL 40s"
#   DefaultReapInterval 10 s → 20 s: FAIL "2 × mgmt.DefaultReapInterval 20s must be < mgmt.ReplicaLiveTTL 30s"
go test -count=1 ./mgmt/... ./hostd/... ./internal/mgmtd/... ./cmd/tw-mgmt/...   # all ok
go test -count=1 ./docs/...                                                       # ok
go test -count=1 -run 'CLIReference|DesignDocs|DocsNameRealCommands|DocRefCheck|DocPolicySnippets|Skill' ./cmd/tw/   # ok
make lint          # ok (changes-check: no upgrade-relevant paths changed)
```

Not run here: the full `make test` (CI runs it on the PR; other branches
were building on this machine). No e2e suite is affected: no value changed.
