Last update: 2026-12-10 17:10 PT. #542 phase 2: an orphaned workerd can't hold its objects after hostd dies.

# Orphaned workerd after a hostd crash (#542, #509 follow-up)

The issue's item: "Make sure an orphaned workerd can't hold ownership after
hostd dies. Today #509 only reaps orphans when hostd restarts, and a live
orphan keeps renewing its node lease, so it blocks takeover by another
host."

## Finding

Already true on master by design, since #698: workerd reaches the bucket
only through hostd's per-instance loopback proxy (`hostd/dobucket`,
random credentials per `Listen`). When hostd dies the proxy dies with it,
and a restarted hostd's proxies don't accept the old credentials. So the
orphan can't renew its node lease and stops by itself. No code change.

`TestAutoFailover/kill` already exercised this by accident: `killHost`
SIGKILLs hostd's process group, and workerd runs in its own (Setpgid), so
the "kill" case left workerd orphaned, though its comment and the docs said
both were killed.

## Change

- `e2e/docluster/failover_test.go`: `kill` now SIGKILLs hostd *and* its
  workerd; new `kill-hostd` kills hostd alone and checks the orphan stops by
  itself within 40 s, and (both kill cases) that the objects answer on h2
  within 20 s of it starting.
- `docs/do-replication.md`: a bullet in "How the bucket is kept safe", and
  the measured numbers.

## Tests

- `go test -tags e2edocluster -run TestAutoFailover ./e2e/docluster/`
  (local RustFS, macOS, Seatbelt): pass. partition t0+45.6 s, 251/251;
  kill t0+46.8 s, object 0.33 s, 10/10; kill-hostd: orphan exited at
  t0+10.6 s, moved t0+46.5 s, object 0.11 s, 10/10.
- `make lint`: pass.
- `make test` (mbp): all pass except `cmd/tw TestUpgradePlanGolden`, which
  passes locally (`go test ./cmd/tw -run TestUpgradePlanGolden`) and isn't
  touched by this branch.
- `make e2e-do-cluster` (full suite, local RustFS): pass, 19 of 19 (596 s).
