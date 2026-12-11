Last update: 2026-12-10 19:30 PT. ADR-060 step 1 (V.10): D1 and KV in a replicated workload restore exactly from the bucket. Pass.

# ADR-060 V.10: platform stores restored from the bucket

`e2e/docluster/stores_test.go` `TestStoresReplicated`: an app with a D1
database and a KV namespace (workerd's own bindings, no DO class of its own)
on tw-hostd -do-bucket. The table's columns default to `random()` and a
millisecond timestamp, which a rebuild from mgmt's statement journal
evaluates again (ADR-060 T.9), so equality shows the copy came from the
bucket.

## Results

- `make e2e-do-cluster` on mbp (OrbStack Docker, RustFS): 19 tests pass, 508 s.
  - h1 wrote 20 D1 rows and 20 KV keys (export 1856 bytes).
  - `--replace` to h2: answered 176 ms after activation; rows, KV and
    `tw d1 export` identical.
  - h2 killed (SIGKILL), redeployed to h1 once the lease expired: answered
    148 ms after activation; identical again.
- Not run locally: mini's Docker daemon didn't answer (`docker info` timed
  out after mini's reboot), so the first local run hung in `startRustFS`'s
  Docker check until the test timeout. Two stale mbp slot locks from
  before that reboot were removed to run there.

## Next (ADR-060 REC.11)

Step 2: store mode, `retire`, `store_replicated` and the degraded start in
mgmt (expand-only migration).
