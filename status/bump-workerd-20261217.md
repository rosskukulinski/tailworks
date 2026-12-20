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

(filled in below)
