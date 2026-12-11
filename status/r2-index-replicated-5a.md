Last update: 2026-12-10 23:45 PT. ADR-060 step 5a: R2 indexes hand over to replicated DO storage.

# ADR-060 step 5a: R2 index

- `hostd/gen/js/store-r2.js`: `adminOps` `objects` (a listing window) and
  `referenced` (which of the given blob IDs the index names, objects and
  multipart parts).
- `store.js` and mgmt: `r2` is replicable (`REPLICABLE_KINDS`,
  `replicableStoreKinds`); fakemgmt matches.
- `mgmt/r2holder.go`: `ListR2Objects` (with a limit, the page size + 1)
  and `R2ReferencedBlobs` ask the holder when the index is retired. A
  failed question is an error, and the fs sweep skips the bucket whole
  (`hostd/r2/sweep.go`), so nothing is deleted on a failed answer.
- Spec and `docs/errors.md`: `store_not_replicable` no longer lists R2.
  `docs/do-replication.md` section renamed "KV namespaces, D1 databases and
  R2 indexes".
- e2e harness: `twEnv.r2Bucket` starts hosts with `-r2-backend s3` on the
  RustFS fixture, so R2 bytes follow the workload in the test.

## Tests

- `TestStoresReplicated` (e2e-do-cluster): the app also writes 5 R2
  objects; the R2 index hands over at seq 1 and its head stays there;
  `GET …/stores/r2/files/objects` lists the 5 through the host;
  `POST …/referenced` answers through the host; R2 objects identical after
  `--replace` and after the kill. Pass.
- `go test ./mgmt -run 'TestStoreRetire|TestR2'`: pass (`TestStoreRetireKinds`:
  R2 and D1 retire, an unknown kind doesn't).
- `make lint`: pass. `make test`: pass. `make e2e-placement`: pass (incl. the journaled R2 move).
