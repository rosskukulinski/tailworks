# flaky-dev-port-802

Fixes #802: `TestResolveDevPort` failed when the fallback port was taken
between pick and re-check.

- The race was in product code: `resolveDevPort`'s fallback listened on
  `127.0.0.1:0`, closed, then probed the same port with `checkDevPort`.
  The fallback now returns the picked port without re-probing; the dev
  server's own bind reports a real collision. `--port` and wrangler
  `dev.port` keep their check.

## Tests

- `go test ./cmd/tw -run TestResolveDevPort -count=200 -race`: ok, alone
  and again concurrently with `make lint test`.
- `make lint test`: lint ok; one unrelated failure,
  `hostd TestFenceClosesOpenWebSockets` (WebSocket not closed within 10 s
  under load), passed on rerun.
- `make changes-check`: ok.
