# kill-push-timeout-1067

Last update: 2026-12-22 PT. Kill push gets its own timeout; mgmt logs kill spans (#1067, option B).

## What changed

- `mgmt.Config.KillPushTimeout` (default 5 s, never below `PushTimeout`)
  bounds the tier-1 kill push (`mgmt/killspans.go` `pushKill`). hostd keeps
  #94's semantics: `POST /v1/push/kill` answers 200 only after workerd's
  in-process kill. Other pushes keep `PushTimeout` (2 s).
- `Kill` logs a `"kill spans"` line, like `"mint spans"`: `load_ms`
  (object + cascade), `store_ms` (kill writes, leases, revocations: pre-push),
  `push_ms`, `post_ms` (custody, key revoke, device delete, audit) and
  `total_ms`, with `object`, `killed`, `pushed`, `errors`.
- `docs/contracts/hostd-api.md`: the in-process push note names the kill bound.

## Tests

- `go test ./mgmt/ -run 'TestKillPush|TestEmbedded|TestMM_F8' -count=3`: pass.
  New: `TestKillPushTimeoutDefault`, `TestKillPushOutlastsPushTimeout`
  (a host answering the kill after 600 ms with PushTimeout 200 ms: plain push
  fails, the kill is reported pushed, and the spans line is logged).
- `make lint`: pass. `make changes-check`: ok (no fragment needed).
- `make test` (mbp, `mbp-test.sh`): pass.
- `make e2e-multimgmt` (local Docker): pass, all S/H scenarios. A first run on
  mbp failed from S5 on because another worktree's run shared the `tw-mm-pg`
  container ("container name already in use", postmaster exit); not this change.
