# compat-playground-614

Part of #614 (nightly e2e-compat): the `ag-playground` failure.

## Root cause

The nightly runs from a LaunchAgent, whose soft `RLIMIT_NOFILE` is 256
(`launchctl limit maxfiles`). Go raises its own soft limit at startup but
restores the original in every child (`os/exec` and `syscall.Exec`), so
workerd ran with 256 descriptors. The playground has 30 SQLite-backed
Durable Object classes; workerd's console showed `Too many open files (os
error 24)` and `SQLITE_CANTOPEN`, and the WebSocket upgrades to
supervisor-agent / routing-agent got 500 and basic-workflow-agent 503.
Earlier runs from an interactive shell (soft limit 1048576) passed, which
is why it looked like a one-off.

## Fix

`hostd.New` calls `inheritNofileLimit` (`hostd/nofile_unix.go`): it sets
the limit to its current, already raised, value, which tells Go not to
restore it in children. Covers tw-hostd, the single-process `tw up` and
`tw dev`.

## Tests

- `go test ./hostd -run TestInheritNofileLimit`: pass with the fix, fails
  without it (child sees 256).
- `ulimit -S -n 256; TW_COMPAT_ONLY='^ag-playground$' make e2e-compat`:
  without the fix FAIL (basic-workflow-agent 503, `accept(): Too many open
  files` in the hostd log); with the fix PASS twice (26 steps).
- `ulimit -S -n 256; make e2e-compat` (the whole suite, as the nightly
  runs it): PASS 74, XFAIL 7, exit 0.
- `make lint`: ok.
- `make test`: ok.
