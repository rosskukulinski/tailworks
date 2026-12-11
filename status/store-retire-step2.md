Last update: 2026-12-10 22:00 PT. ADR-060 step 2 (REC.11): mgmt can retire a store's journal; a retired journal is never served.

# ADR-060 step 2: retired store journals

Design: `docs/design/adr/060-platform-stores-off-mgmt.md` (I.11, I.12,
I.16, I.17, REC.17). Step 1 (V.10) is `status/stores-replicated-v10.md`.

## What's built

- **Schema:** `stores.retired_seq`, `retired_at`, `retired_host`
  (expand-only migration `202612110300_store_retire`).
- **API:** `POST /v1/tenants/{id}/workloads/{workload}/stores/{kind}/{name}/retire?epoch=`
  (host role) with `{after, incarnation}`: fenced to the lease holder,
  conditional on head and incarnation (`store_conflict`), idempotent at the
  same head, audited once (`store_retire`). `Store.retired` in the store's
  metadata. New codes `store_replicated`, `store_not_replicable`
  (`docs/errors.md`); the `StoreConflict` response lists them.
- **Refusals:** a retired store's journal answers `409 store_replicated` to
  reads and appends, from hosts and admins (`tw kv key get/list/put` too).
  The append transaction checks it, so a retire racing an append can't
  slip an entry in. Retire is refused for R2 (the blob sweep reads its
  index), for a replica or a workload with replicas
  (`store_not_replicable`), and while an older tw-mgmt replica is live
  (`503 store_unavailable`; the store keeps journaling and retries).
- **Downgrade guard (REC.17):** the first retire raises
  `schema_meta.min_binary_version` to this tw-mgmt's version, in the same
  transaction (never lowers it; dev builds leave it).
- **hostd:** `/v1/store/retire` on the platform's local store API, passed
  to mgmt with the lease epoch; `mgmtapi.RetireStoreJournal`.
- **store.js:** `store_replicated` fails closed. Before, `fresh()` served the
  local copy on any catch-up error but `lease_lost`, and `unreachable()`
  counted unknown codes as "journal down" (which opens the breaker and
  serves local data). Both now treat `store_replicated` as fatal.
- **fakemgmt:** the retire route, `RetireStore` for tests, and the
  journal's `store_replicated` answers.

Nothing calls retire yet: the replicated path in `store.js` is step 3.

## Tests

- `go test ./mgmt -run 'TestStoreRetire|TestStores|TestStoreDegraded|TestKV|TestD1|TestR2'`: pass.
  `TestStoreRetire` (conditional, fenced, idempotent, frozen for hosts and
  admins, audited once, delete and recreate), `TestStoreRetireKinds`
  (R2 refused, D1 retires), `TestStoreRetireReplicaGroup`,
  `TestStoreRetireRaisesMinBinary` (both dialects via `forEachStore`).
- `go test ./hostd -run 'TestWorkersKVRetiredJournal|TestWorkersKVMove|TestPlatformStore$'`:
  pass. `TestWorkersKVRetiredJournal` (real workerd): after a restart with
  the journal retired, KV get and put fail with `store_replicated`. With
  the old `store.js` it **fails**: the host served the old value.
- `go test ./hostd/fakemgmt` (route drift): pass.
- `make lint`: pass. `make test`: one failure on the first run,
  `TestTenantRolesConsistent` (the new host-only route has to be listed in
  `tenantOperatorRoutes`, as `…/status` is); fixed, then
  `go test -race ./mgmt/...`: pass. Every other package passed in that run.
- `make test-pg`: pass. `make e2e-upgrade`: pass. (mbp was asleep, so both
  ran on mini, whose Docker is back.)
- `make changes-check`: ok (`schema-expand`, `protocol`;
  `changes/store-retire-step2.md`).
