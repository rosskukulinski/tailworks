# workerd-1.20261208

Bumps the workerd pin from 1.20261121.1 to 1.20261208.1 for issue #702 (the
pin's V8 was a milestone behind Chrome stable).

- `make v8-check`: workerd 1.20261208.1 carries V8 15.9.128.39 (Chrome 159),
  the same milestone as Chrome stable 159.0.8154.58.
- `internal/compatflags.Experimental`: `rpc_dispose_cancels_call` dropped
  (no longer experimental), `internal_new_http_client` added.
- Found and fixed: since workerd 1.20261124.2 (cloudflare/workerd#8650)
  tcmalloc reads `/sys/devices/system/node` at startup and CHECK-fails on
  EACCES, so every Landlock-sandboxed workerd on Linux aborted.
  `internal/procsb` now allows that tree read-only. Reproduced and verified
  in the `twd-dev` Lima VM (Landlock): `TestWorkerdUnderSandbox` fails
  without the fix and passes with it. This is also why Dependabot's #692
  failed.
- Pyodide: the new workerd asks for `pyodide_314.0.6_2026-08-17_13`, not
  `_12`. `TestBundlesMatchWorkerd` didn't notice because it checks only the
  version and date in the binary, not the trailing build number. `make
  e2e-compat` caught it: py-image-gen and py-mcp-server failed to fetch the
  bundle. `internal/pyodide/bundles.txt` is updated.

## Tests
- `make lint test` (macOS): pass.
- `make e2e-compat`: all JS projects pass. Two Python projects failed until
  the bundle fix; after it, `TW_COMPAT_ONLY=py- make e2e-compat` passes all 21.
- `make e2e-do-cluster`: pass.
- Lima twd-dev (Landlock): `internal/procsb` and the hostd Sandbox/Landlock/Python
  tests pass.
- `hostd:TestWorkerdEnvNotInherited` failed on Linux CI: the new workerd sets
  `GLIBC_TUNABLES=glibc.pthread.rseq=0` for itself and re-execs (the
  `glibc.pthread.rseq=0` string is in the binary). Nothing reaches it from
  hostd. The test now accepts that one variable with exactly that value and
  still requires everything else to be absent. It passes in Lima twd-dev
  (none and landlock).
