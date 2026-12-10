Last update: 2026-12-10 PT. #762 fixed: the old run's monitor "done" no longer clears `running` during a new start().

# container-gen-race-762

Issue #762: in the container polyfill (`js/packages/tailnet/src/container.ts`),
`watch()` and `monitor()` cleared `running` when a `monitor` op for gen `g`
returned `done` and `gen === g`. `start()` sets `running` at once but updates
`gen` only when hostd answers, so the previous run's `done` (a destroy, or an
exit) arriving in between cleared `running` for the new run, and a second
`start()` was accepted.

## Change

- Both places now clear only when `gen === g && !starting`, as `op()` already
  does for `container_not_running`. `monitor()` still returns or throws for the
  run it was called on; only the clear is skipped.
- `hostd/gen/js/tw-rt.js` regenerated with `make gen-js`.
- New `js/packages/tailnet/test/container.test.js`: a fake `ctr` op layer
  drives start (gen 1) → destroy → start (gen 2 pending) → gen 1's `done`,
  through both the background watch and `monitor()`, and checks `running`
  stays true, a second `start()` throws, and gen 2's own `done` still clears
  it. Both cases fail without the fix.

## Tests

- `node --test js/packages/tailnet/test/container.test.js`: both cases fail
  before the fix, pass after.
- `make lint`: ok. `make test`: ok. `make test-js`: ok.
- `go test -count=1 -run TestContainerPolyfill ./hostd/`: ok.
- `make templates-typecheck`: ok. `make test-sdk`: ok.
- `make changes-check`: ok (no fragment asked for).
- `make e2e-compat`: 79 PASS, 2 FAIL, both unrelated and both pass on a
  rerun (`TW_COMPAT_ONLY='^(openauth|ag-mcp-worker-auth)$'`):
  ag-mcp-worker-auth (the tailnet issued no HTTPS certificate within 8m) and
  openauth (`KV PUT failed: 400 Invalid expiration_ttl of 59`, a
  TTL-rounding flake: openauth's computed TTL landed one second under KV's
  60 s minimum). The deployed compat projects don't start containers.
- Not run: `make e2e-container` (Linux + KVM).
