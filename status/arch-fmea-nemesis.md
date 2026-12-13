Last update: 2026-12-12 21:20 PT. FMEA nemeses for the four failure modes
without fault injection (issue #904): control-plane blackhole, ENOSPC on a
host and on mgmt, a panic in one tenant's registry.

## What's built

- `e2e/dataplane/nemesis_fmea_test.go`: four single-fault nemeses,
  `TestDataplaneFMEAControlBlackhole`, `…HostENOSPC`, `…MgmtENOSPC`,
  `…TenantPanic`. Each starts its own small cluster (mgmt on SQLite, `h1`
  and `h2`, the dp workload on `h1` under a client probe), injects one
  fault and asserts the behaviour the FMEA table, ADR-028 and docs/locks.md
  document, with deadlines. `make e2e-dataplane` runs them with
  `TestDataplane` (`-run TestDataplane` matches); `TW_DP_SCENARIO` set
  skips them. Every new package-level name starts with `fmea`; the shared
  harness is untouched (`hostArgs` carries the extra flags, mgmt's state
  dir is a symlink, the rig has its own fake Tailscale API).
- `netd/testpanic_hook.go` (build tag `twtestpanic`) and
  `netd/testpanic_nohook.go`: a hook at the top of every object join
  goroutine that panics in the registry of the tenant named by
  `TW_TEST_PANIC_TENANT`. One call added in `Registry.join`
  (`netd/registry.go`). Release builds compile the no-op.
- Ledger: `e2e/dataplane/ledger/fmea.md` (observed behaviour per nemesis,
  finding FM1, what is recorded rather than gated, harness notes, run
  log). Index line in `e2e/dataplane/LEDGER.md`; a section in
  `e2e/dataplane/LOOP.md`.

## Results (2026-12-12, macOS, shared machine)

```
go test -tags e2edataplane -count=1 -v -timeout 20m -run 'TestDataplaneFMEAControlBlackhole$' ./e2e/dataplane/
  ✓ R6-1 existing flows continue without control: 220 ok, 0 failed, longest gap 1.7s
  ✓ R6-2 h1 live at mgmt in 31 of 31 polls during the blackhole; dp active/ready at its end
  ✓ R6-3 a deploy issued 15s into the blackhole was active/minted when it ended 47s later
  ✓ R6-4 the stalled create was active 0.2s after control returned
  --- PASS (94.73s)
go test -tags e2edataplane -count=1 -v -timeout 20m -run 'TestDataplaneFMEAHostENOSPC$' ./e2e/dataplane/
  ✓ R8-1 h1 live at mgmt in 18 of 18 polls with its disk full; hostd stayed up
  ✓ R8-2 reads with the disk full: 28 ok, 1 failed
  ✓ R8-3 DO writes with the disk full: 0 ok, 57 failed map[500:57] (recorded); a deploy onto the full host ended failed/minted: mkdir …: no space left on device
  ✓ R8-4 1 workerd killed with the disk full: not back within 20 s (mgmt saw crashloop/ready); dp wrote again 6.7s after space returned; a new deploy onto h1 then succeeded
  ✓ R8-5 counter monotonic across the fault; 19 acknowledged before the heal, 37 now
  --- PASS (73.86s)
go test -tags e2edataplane -count=1 -v -timeout 20m -run 'TestDataplaneFMEAMgmtENOSPC$' ./e2e/dataplane/
  ✓ R9-1 a deploy with the disk full → 500 internal ("database or disk is full (13)"); a read → ok
  ✓ R9-2 hosts map[h1:stale h2:stale] at mgmt 15s into the outage; both non-live from t0+9.6s (HostLeaseTTL 10s)
  ✓ R9-3 dp fenced from t0+29.4s (FenceAfter 30s, MaxFenceAfter 40s); 86 ok before the fence, none failed before it
  ✓ R9-4 hosts live 0.5s after space returned, dp serving 3.8s after (epoch 1 → 1), a new deploy succeeded, store quick_check "ok"
  ✓ R9-5 counter monotonic across the fence; 105 acknowledged before the heal, 121 now
  --- PASS (61.79s)
go test -tags e2edataplane -count=1 -v -timeout 20m -run 'TestDataplaneFMEATenantPanic$' ./e2e/dataplane/
  ✓ R20-1 hostd h1 exited with status 2 0.0s after tenant B's create (no recover boundary: #896)
      panic: twtestpanic: injected panic in tenant tn_521c8e54's registry join goroutine (object tiny-p722qkkadn)
  ✓ R20-2 tenant A's dp down 5.5s (exit to first answer after the restart; restart delay 2s): 1 ok, 1 failed map[transport:1], longest gap 5.3s
  ✓ R20-3 dp answered 3.5s after the restart, active at epoch 1 (was 1)
  ✓ R20-4 1 workerds of the crashed hostd, none alive after the restart
  ✓ R20-5 counter monotonic across the crash; 19 acknowledged before it, 32 now
  ✓ R20-6 tenant B's deployment active after the restart
  --- PASS (23.44s)
```

After `git merge origin/master` (which brought `mgmt/timing.go` and
`TestTimingRelations`, #900), the four again on the merged tree:

```
go test -tags e2edataplane -count=1 -v -timeout 20m -run 'TestDataplaneFMEA(ControlBlackhole|HostENOSPC|MgmtENOSPC|TenantPanic)$' ./e2e/dataplane/
--- PASS: TestDataplaneFMEAControlBlackhole (94.60s)
--- PASS: TestDataplaneFMEAHostENOSPC (71.62s)
--- PASS: TestDataplaneFMEAMgmtENOSPC (72.18s)
--- PASS: TestDataplaneFMEATenantPanic (27.82s)
ok  	github.com/rosskukulinski/tailworks/e2e/dataplane	266.557s
  R6-1 238/238 flows (gap 0.4 s), R6-3 stalled 46 s, R6-4 active 0.2 s after the heal
  R8-2 29/29 reads, R8-3 0/58 writes (recorded), R8-4 serving 6.5 s after the heal, 19 → 38
  R9-2 stale at t0+9.9 s, R9-3 fenced at t0+30.0 s, R9-4 live 1.0 s / serving 2.5 s after the heal, 125 → 139
  R20-1 exit 2 at 0.0 s, R20-2 tenant A down 5.5 s, R20-3 serving 3.5 s after the restart, 18 → 30
```

`make lint`: exit 0 (api-check, compat-check, changes-check, gofmt, vet
including `GOOS=linux` for the dataplane tags, staticcheck, govulncheck,
check-secrets ok), run before the merge; after it, gofmt, `go vet` for the
dataplane tags (darwin and `GOOS=linux`) and both `netd` tag states were
re-run clean. The full dataplane suite (`make e2e-dataplane`) was
not run here (shared machine); the nightly runs it.

## Findings

- FM1, #1029 (`dataplane-chaos`, `bug`, `needs-decision`): hostd's child
  ledger (`children.json`, #432) is saved as a temp file plus rename, which
  fails on a full disk; a hostd crash while the disk is full would leave
  the workerds spawned in that window unreaped. Low impact; options in the
  issue.
- Recorded, not gated (ledger "Recorded, not gated"): a Durable Object
  write that fails on ENOSPC reaches the tenant as a bare `500`; a
  crash-looping workerd's log tail is empty while the disk is full;
  `bootstrap_failed` on a create during a control blackhole needs netd's
  2-minute `JoinTimeout`, past this nemesis's budget.

## Decisions and gaps

- The fence constants are `hostd.DefaultFenceAfter` (30 s),
  `hostd.MaxFenceAfter` (40 s), `mgmt.HostLeaseTTL` (10 s) and
  `mgmt.NamespaceLeaseTTL` (45 s) (`hostd/host.go`, `mgmt/types.go`); the
  mgmt-ENOSPC nemesis asserts against those. `mgmt/timing.go` and
  `TestTimingRelations` (#900) landed on master after this branch
  started; after the merge the nemesis's upper fence bound is
  `hostd.MaxFenceAfter + mgmt.FenceMargin`, the edge that test keeps under
  the namespace lease.
- The issue's "blackhole the control URL" is Tailscale control (FMEA row
  6), not mgmt; a mgmt partition is the existing `cut-*` faults. The
  nemesis blackholes control and asserts that mgmt-side liveness and the
  fence are *unaffected*.
- The ENOSPC nemeses need a small filesystem. macOS: a sparse HFS+ image
  via `hdiutil` (no root). Linux: tmpfs, as root or with passwordless
  `sudo -n` (GitHub's runners have it); otherwise they skip with a message
  naming the platform. SQLite reuses its WAL's space after a checkpoint, so
  the mgmt nemesis truncates the WAL (`PRAGMA wal_checkpoint(TRUNCATE)`)
  before filling the disk; the host nemesis can't do that to a Durable
  Object's SQLite inside workerd, so its write failures are recorded, not
  gated (in this run all 57 failed anyway).
- The panic nemesis asserts today's fate (process exit, status 2; the
  harness plays the service manager, restarting after the documented 2 s
  of `RestartSec=2` / launchd `ThrottleInterval` 2) and points at #896,
  which decides whether that changes. Its first version measured tenant
  A's outage between the exit and the restart, a near-zero window when
  the harness restarts at once; it now measures from the exit to the
  first answer after the restart.
