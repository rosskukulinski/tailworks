Last update: 2026-12-12 PT. `tw undeploy --forget` now clears everything but the audit log (#840 follow-up).

# forget-clears-stores

Ross's decision on #840: "only the audit stays. Everything else should be
cleared out." PR #849 kept stores, secrets and policy; this branch deletes
them.

## What a forget deletes now (besides #849's deployments, objects, host DO storage)

- **Platform stores** (KV, D1, R2 indexes): `stores` rows and
  `store_entries` (a rejournal in progress included), and each data key in
  custody; audited `store_delete` each (reason `workload forgotten`).
  Stores are keyed by the replica group's base name (`storeScope`), so
  forgetting `<w>--r<n>` deletes none, and forgetting `<w>` deletes them.
- **Queues**: queues are tenant-scoped and shared, so a forget deletes the
  queues any deployment of the workload declared (producer, consumer, DLQ)
  that no other workload's latest deployment (bar its own replicas)
  declares, with their messages and data keys; audited `queue_delete`.
  A replica's forget deletes no queue.
- **Secrets**: one custody entry per workload (ADR-034), deleted; audited
  `secret_delete` per name. Secret grants are releases, not stored rows.
- **DO volume key** (`tw/<t>/volumes/<w>/dek`).
- **Hosts** (`hostd/workloadpurge_r2.go`): the workload's R2 blobs
  (fs backend: `r2/t/<t>/w/<w>/`; other backends warn, as the tenant purge
  does) and its request logs. A replica name removes no blobs. Blobs on a
  host that never ran it go to the existing R2 sweep (the index is gone).
- Custody entries go before the transaction (tenant-purge order: a failed
  forget can be rerun), keys of stores created during it after.
- `409 workload_running` also while a replica or preview of the workload
  runs (they use its stores/secrets).
- API answer and `workload_forget` audit gain `stores`, `queues`, `secrets`.

## Not done: policy

mgmt has no workload-scoped policy rows. The only per-workload policy is
what `tw policy --apply` merged into the tenant's tailnet policy file,
which tailworks only ever adds to (RT-06) and whose tags can be shared.
Filed #850 (`needs-decision`); the CLI says those entries stay.

## Tests

- `make lint`: pass.
- `make test`: pass (all packages).
- `make test-pg`: pass, incl. `TestWorkloadDataStore/postgres`; the new
  `TestForgetWorkloadDataAPI` and `TestForgetWorkloadReplicaDataAPI` also
  run against Postgres (pass).
- `make e2e-placement`: pass (forget now also checks the D1 store goes).
- `make e2e-queues`, `make e2e-do-cluster`, `make e2e-multimgmt`: pass.
- `make changes-check`: pass (updated `changes/undeploy-forget.md`, still unreleased).
- Skipped: `make e2e-compat` (no bindings runtime change).
