Last update: 2026-12-12 PT. sbxnet.Intercept refuses host names Lookup would never resolve (#929, FZ-09).

# fz-sbxnet-intercept-929

## What changed

- `netd/sbxnet/sbxnet.go` `parseAddr`: after lowercasing, trims all
  trailing dots (not just one). An IP literal or `*` is accepted as before.
  Any other host must be labels of `[a-z0-9-_]` with no empty label,
  optionally with a leading `*.` (new `validHostName`). This refuses `..`,
  `a\b`, `x..y`, `.a`, `a.*.b` and non-ASCII names at registration, so an
  intercept the container could never reach through DNS is not registered.
  `0..` now registers host `0`, which Lookup resolves.
- `netd/sbxnet/fuzz_dns_test.go` `FuzzIntercept`: the Lookup oracle is
  unconditional. The `TW_FUZZ_STRICT` gate for trailing dots and backslashes
  is gone.
- `netd/sbxnet/sbxnet_test.go`: new `TestInterceptHostName` covers `..`,
  `a\b` and the other refused forms, plus accepted forms (trailing dots,
  `_`, `*.`, `*`, `0..`) that Lookup must then resolve.

## Commands run

- `go test -count=1 -run TestIntercept ./netd/sbxnet/`: ok
- `TW_FUZZ_STRICT=1 go test -count=1 -run '^FuzzIntercept$' ./netd/sbxnet/`:
  ok (saved inputs `..` and `0..` pass)
- `TW_FUZZ_STRICT=1 go test -run '^$' -fuzz='^FuzzIntercept$' -fuzztime=30s ./netd/sbxnet/`:
  PASS (about 110k execs)
- `go test -run '^$' -fuzz='^FuzzDNS$' -fuzztime=30s ./netd/sbxnet/`: PASS
  (about 645k execs)
- `make changes-check`: ok (no upgrade-relevant paths changed)
- `make lint test` after merging `origin/master`: lint ok, `netd/sbxnet` ok.
  Six `make lint test` runs from other worktrees shared the machine, and
  unrelated packages failed under that load: `internal/mgmtd`
  TestStartCloseBudget (timing budget), `hostd` TestR2Streaming /
  TestRealMgmtStores, and 20m timeouts in `mgmt` and `cmd/tw`. Rerun alone:
  - `go test -race -count=1 -run TestStartCloseBudget ./internal/mgmtd/`: ok
  - `go test -race -count=1 -run 'TestR2Streaming|TestRealMgmtStores' ./hostd/`: ok
  - `go test -race -count=1 ./mgmt/ ./cmd/tw/`: `cmd/tw` ok; `mgmt` failed only
    TestWarmKeyRefillRespectsThrottle, the known flake #956, which then
    passed with `-count=3 -run TestWarmKeyRefillRespectsThrottle`.

## Skipped

- `make e2e-compat`: needs Docker containers; not run here. The change is
  confined to validating intercept registration addresses in `sbxnet`.
