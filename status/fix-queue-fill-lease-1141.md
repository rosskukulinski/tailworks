Last update: 2026-12-17. Queues: extend a batch's leases from the first claim (#1141). Done; PR open.

# fix-queue-fill-lease-1141

## Problem

`hostd.claimBatch` long-polls for a first message, then keeps pulling to
fill the batch until `max_batch_timeout`. Each pull leases its messages for
the visibility timeout, but nothing extended those leases until `runBatch`
started its ticker. A fill that reached mgmt more than the visibility
timeout after the first claim (one slow pull on a loaded host) found the
first message visible again and claimed it again: the same message twice
in one batch, attempts +1 (seen as the `RetryWithDelay` flake in #1141).

## Fix (maintainer's option 1)

- `hostd/queuelease.go` (new): `leaseKeeper`, the extension ticker that
  used to live in `runBatch` (every vis/3, extend all held leases by vis),
  now started by `claimBatch` as soon as the first claim returns. Fill
  pulls add their leases to it (`add`). `Stop` cancels it and waits for an
  extension in flight.
- `hostd/queues.go`: `claimBatch` returns the keeper with the batch;
  `runBatch` takes it and calls `Stop` after `queue()` returns, before
  settling (where its own ticker used to stop). One ticker per batch, no
  gap between fill and run. `runBatch` lost its now-unused `vis` parameter.
  Lease semantics in mgmt are unchanged.
- Docs: `docs/queues.md` and `docs/limits.md` say the batch is extended
  while it fills, too. Release note `changes/fix-queue-fill-lease-1141.md`
  (kind fix: users could have seen a duplicate within a batch).

## Tests

- New `TestClaimBatchFillKeepsLeases` (`hostd/queuelease_internal_test.go`),
  on synctest's virtual clock with an in-memory mgmt (an `http.RoundTripper`
  that implements claim and extend on the virtual clock): vis 3 s, batch of
  2, 1 s batch timeout, the fill pull reaches mgmt 6 s after the first
  claim. Asserts the batch is just `m1` at attempt 1 and mgmt counts 1
  attempt; then that `m1` stays hidden 30 s later while the keeper runs, and
  comes back at attempt 2 once it is stopped and vis passes.
  - Fails without the fix (keeper started only after the fill, i.e. the old
    timing): `batch = [m1(attempt 1) m1(attempt 2)], want just m1(attempt 1)`.
  - Passes with it.
- Lima `twd-dev` (8 vCPU, load average ~16.7 from 16 × `yes > /dev/null`),
  branch copied with `git archive`, `npm ci`, `go test -c ./hostd/`:
  - `hostd.test -test.run '^TestQueues$|^TestClaimBatchFillKeepsLeases$' -test.count=20`: PASS.
  - `hostd.test -test.run '^TestRealMgmtStores$/^Queues$' -test.count=20 -test.v`:
    PASS, 20/20 `TestRealMgmtStores/Queues/RetryWithDelay` (4.0-5.5 s each),
    no skips or failures in the whole Queues suite.
- Mac (no artificial load):
  - `make lint test`: lint ok. First test run failed `TestPanicGuardRoster`
    (the guarded goroutine moved from `runBatch` to `keepLeases`; roster
    updated). Second run failed only `TestPublicHTTPSRequired` (unrelated
    flake, filed #1143; passes 5/5 alone with `-race`). `make test` again:
    pass.
  - `make e2e-queues`: pass (`TestQueuesMultiHost` 22.5 s).
  - `make changes-check`: ok.
