Last update: 2026-12-10 23:10 PT. ADR-060 step 4: `tw kv key …` on a handed-over namespace goes through the workload's host.

# ADR-060 step 4: KV admin through the holder

- `mgmt/kvholder.go`: `ListKV`, `GetKV`, `PutKV`, `DeleteKV` check whether
  the namespace's journal is retired; if so they call the namespace's Store
  object through `storeAdmin` (generalised from `d1Admin`, `mgmt/d1.go`).
  mgmt still validates keys, values, expirations and metadata, and audits
  writes (`kv_put`/`kv_delete` with `replicated: true`). Journaled
  namespaces keep the journal path (which works without a running
  workload).
- `hostd/gen/js/kv.js`: `adminOps` `get`, `list`, `put`, `delete` over the
  kind's own ops (values as base64).
- Spec: the four KV operations say so. Docs: the step 3 known limit is
  replaced (`docs/do-replication.md`), `docs/errors.md`,
  `changes/kv-admin-holder-step4.md`.

## Tests

- `TestStoresReplicated` (e2e-do-cluster, RustFS): after the hand-over,
  list (20 keys), get, put (the app sees it), delete (then 404) through
  mgmt's KV API, and the journal head is unchanged. Pass.
- `make lint`: pass. `make test`: pass.
