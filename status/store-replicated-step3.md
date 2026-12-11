Last update: 2026-12-10 22:50 PT. ADR-060 step 3: KV and D1 hand over to replicated DO storage; writes skip mgmt.

# ADR-060 step 3: replicated KV and D1 stores

Builds on step 2 (`status/store-retire-step2.md`, #811).

## What's built

- **hostd/gen:** the platform worker gets `TW_STORES_REPLICATED = "1"` when
  the instance runs in cluster mode and the app has stores
  (`storesreplicated.go`, one call in `gen.go`).
- **store.js:**
  - `canReplicate`: the flag plus a KV or D1 kind (the R2 index keeps its
    journal).
  - `#handover`: catch up with the journal, retire it at that head
    (`/v1/store/retire`), then mark the object `mode=replicated`.
    `store_conflict` catches up again; `store_replicated` with a copy that
    synced here adopts it (a crash between retire and the mark); one that
    never synced fails closed. A store mgmt doesn't know yet is created by
    its first (journaled) write and hands over on the next call. Any other
    failure (mgmt down, an older mgmt replica live, `store_not_replicable`)
    keeps journaling and retries after `HANDOVER_RETRY_MS` (60 s).
  - `replicated` needs both the flag and the mark, so a stale mark on a
    host without the bucket takes the journal path, which mgmt refuses.
  - Replicated: `commit` is one transaction on the object's own storage
    (a kind that throws rolls it back, no degraded record); `sync` and
    `fresh` return at once; `writeDirect(fn)` runs fn in one transaction.
- **store-d1.js:** `write` uses `writeDirect`, so a replicated D1 write runs
  once instead of a trial run plus an apply.
- Docs: do-replication.md "KV namespaces and D1 databases" and a known
  limit (`tw kv key …` on a handed-over namespace fails until step 4;
  journal sizes freeze), `errors.md`, `changes/store-replicated-step3.md`.

## Tests

- `go test ./hostd/gen -run TestStoresReplicatedBinding`: pass.
- `make e2e-do-cluster` on mini (RustFS): all 19 tests pass, 544 s.
  `TestStoresReplicated` (extended):
  - D1 and KV handed over at journal seq 1; the head stayed 1 through 20
    writes of each (the writes skip mgmt);
  - identical rows (incl. `random()`/timestamps), KV and export after
    `--replace` (answered 132 ms after activation) and after h2 was killed
    (82 ms);
  - journal heads unchanged after both moves;
  - forced to h3 (no bucket): `/dump` fails with
    `D1_ERROR: [store_replicated] …`, nothing served.
- `make lint`: pass. `make test`: pass. `make e2e-placement`: pass (the
  journaled D1 move, `TestD1SurvivesRestartAndMove`, shares the changed
  store.js).
