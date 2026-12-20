# bump-workerd-20261217

Pins workerd 1.20261217.1 (V8 16.0.141.12, Chrome 160). It was 1.20261208.1.
This replaces Dependabot PR #1127.

- `package.json` and `package-lock.json`: lockfile written with npm 10.9.
- `internal/version.WorkerdPin`, `cmd/tw/state.go` fix text, and the
  version named in `internal/pyodide/bundles.txt` and `docs/COMPAT.md`.
- `internal/compatflags.Experimental`: adds `import_defer` and `udp_egress`,
  and removes `enable_abortsignal_rpc`, which is no longer experimental.
- `cmd/tw/up_preflight.go`: `workerdRuns` puts `workerd --version` on one line,
  because the output now has a second `v8 …` line. Every other reader checks
  for the date substring, so the extra line doesn't affect them.
- The Pyodide bundles are unchanged (`TestBundlesMatchWorkerd` passes).
- The platform compatibility date is 2026-04-01, so the 2027-01-12 AbortSignal
  RPC default doesn't affect it.

## Tests

All runs were on mini (mbp was asleep).

- `make lint`: pass.
- `make test`: one failure, `TestAPIRateLimitBehindTailnetHandler` (mgmt). It
  failed while mini's load was 41. It passes alone (`go test -count=3 -run
  TestAPIRateLimitBehindTailnetHandler ./mgmt/`), and nothing it touches
  changed in this branch. Its token bucket runs on the wall clock, so I
  filed it as a flaky test.
- `make e2e-upgrade`: pass.
- `make e2e-do-cluster`: pass. `TestUpstream*` skip, as on master: they
  need a workerd built with the upstream patches.
- `make e2e-compat`: pass (the expected XFAIL list).
- `go test ./internal/compatflags/ ./internal/pyodide/ ./internal/version/`:
  pass. `sh scripts/v8-check.sh`: V8 16.0.141.12 (Chrome 160), and Chrome
  stable is 159.
