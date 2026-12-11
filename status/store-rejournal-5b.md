Last update: 2026-12-11 00:40 PT. ADR-060 step 5, part 2: `tw store rejournal` rebuilds a handed-over store's journal and pins it.

# ADR-060 step 5, part 2: rejournal (I.13)

Part 1 (recover, retention, messages) is `status/store-recover-5.md`
(#819).

## What's built

- **mgmt:** `POST …/stores/{kind}/{name}/rejournal` (admin, tenant:data;
  `{release}`) and the host-only `POST …/rejournal-host?epoch=`
  (`begin`/`append`/`commit`; appends get the journal append's body
  limit). The rebuild writes a new incarnation (key in custody); `begin`
  drops an unfinished one; `commit` swaps it in, deletes the old entries
  and key, un-retires the store, clears a degraded record and pins it
  (`stores.journal_pinned_at`, expand-only migration
  `202612110800_store_rejournal`, with `rejournal_inc`/`rejournal_head`).
  Retire refuses a pinned store (`store_not_replicable`). Audited
  `store_rejournal`, `store_rejournal_release`.
- **store.js:** `adminOp("rejournal")` runs in the object's chain: the
  kind's `snapshot`, written in chunks (≤128 entries, ≤3 MiB), commit, then
  the object journals again (inc, seq, mode cleared).
- **Snapshots:** KV (one entry per key, as its put wrote it); D1 (what
  `tw d1 export` writes: schema, rows as `quote()`d literal INSERTs, no
  rows of virtual tables, batched ≤500 statements / 1 MiB); R2 (puts,
  unfinished uploads and parts).
- **hostd:** `/v1/store/rejournal`, `mgmtapi.RejournalStoreHost`.
- **CLI:** `tw store rejournal <d1|kv|r2> <name> [--release]`, schema def,
  `docs/cli.md`. Docs: do-replication.md "Going back to mgmt's journal"
  and the turning-the-bucket-off limit.

## Tests

- `go test ./mgmt -run TestStoreRejournal`: phases, stale begin dropped,
  wrong incarnation and epoch refused, journal after commit is exactly
  the snapshot, journaled again, retire refused while pinned, release.
- `TestStoresReplicated` (e2e-do-cluster): back on h1 with 3 new D1 rows,
  rejournal D1, KV and R2 (journaled again, pinned; a new KV write reaches
  mgmt's journal), then forced to h3 without the bucket: it serves the
  same KV keys, R2 objects and D1 rows (identical, `random()` included)
  from mgmt's journal. Pass.
- `make lint`: pass (after marking `RejournalStoreHost` `x-tw-audit: true`:
  its commit is audited; `TestSpecConventions` caught it).
- `make test`: pass except that spec check (fixed); then
  `go test -race ./mgmt/... ./hostd/fakemgmt ./cmd/tw`: pass.
- `make test-pg`: pass. `make e2e-upgrade`: pass.
