Last update: 2026-12-12 PT. Issue #827: e2e-tw-upgrade "runs the wrong version" flake root-caused and fixed.

## Root cause

The restarted tw-mgmt wasn't blocked on its tailnet listener: the
in-process hostd heartbeat (no tailnet involved) timed out in the same
window. A goroutine dump taken while a health probe hung (reproduced in the
Linux VM, see below) showed mgmt's single SQLite connection inside `fsync`
of a WAL commit (`TouchHost` from the heartbeat), with every other store
user (status, warm keys, replica registration, DO failover, upgrade loop)
queued in `database/sql.(*DB).conn` behind it.

The fsync was slow because `tw upgrade` had just dirtied several hundred
MB on the same disk (the extracted release in `<state>/upgrade`,
install.sh's copy into the prefix, the backup) and started the new
release straight away, so writeback ran during the 20 s health window.
On a slow disk mgmt's commits waited behind it and mgmt answered nothing
for the whole window. waitHealthy reported only its last probe, so the
"runs 0.0.1" answers from earlier probes were lost.

## Fix

- `cmd/tw/upgrade_flush.go` (+ `_linux`/`_other`): after install.sh,
  delete the extracted release (deleted files need no writeback) and
  flush the file systems holding the prefix and the state dir (Linux
  `syncfs`, elsewhere `sync`) before starting tw. The wait moves out of
  the health window, and the backup and binaries are durable first.
- `cmd/tw/upgrade_healthwhy.go`: the health failure reason keeps the
  last thing mgmt said ("mgmt replica … runs 0.0.1") when a later probe
  got no answer ("…; then mgmt: … deadline exceeded"). The e2e assertion
  is unchanged: a wrong-version N+1 must be rolled back, and the reason
  must name the wrong version mgmt reported.

## Reproduction

- macOS, 36 `yes` CPU hogs on 18 cores: passes (CPU load alone doesn't do it).
- Lima `twd-dev` (Linux arm64), test binary under
  `systemd-run --scope -p CPUQuota=200% -p "IOWriteBandwidthMax=/dev/vda 25M"`:
  - before the fix: 1 of the 4 runs reached the upgrade cases and failed
    exactly like CI (`health: mgmt: Get "http://100.64.0.1/v1/status":
    context deadline exceeded after 20s`). The goroutine dump is the one
    described above. The other 3 runs failed earlier, at the test's first
    `tw up`, from the same writeback after the test's own `go build`s (not
    seen on CI, and not changed here).
  - after the fix: all 3 of the 6 runs that reached the upgrade cases
    passed, with no health probe over 4 s ("runs 0.0.1" every time). The
    other 3 failed at the first `tw up` as before.
  - Without throttling, and at 40M / 25M without the CPU quota: passes before and after.

## Tests

- `go test ./cmd/tw -run 'TestUpgradeHealthWhy|TestUpgradeFlush|TestGate'`: ok
- `make lint`: ok
- `make test`: ok
- `make e2e-tw-upgrade` (macOS) 3 times in a row: all pass (TestTwUpgradeSingleMachine 67-69 s)
