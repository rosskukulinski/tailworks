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
