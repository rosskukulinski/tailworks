Last update: 2026-12-12 17:00 PT. Issue #834 (DO storage lifecycle), A+B implemented.

# DO storage lifecycle (#834)

Decision on the issue: A + B.

## A: stale copies are deleted

- hostd (`hostd/dostoragegc.go`) reports, every 5 min after the first
  successful assignment sync, the DO storage copies it holds for workloads
  not assigned or running here, with the epoch in their `do.epoch`
  (`HeartbeatRequest.doStorage`). Copies without a `do.epoch` are never
  reported (kept, as `prepareDOStorage` keeps them).
- mgmt (`mgmt/dostoragepurge.go`, `staleDOStorageFor`) reads the lease rows
  (one batched query) and answers `staleDOStorage`: copies whose lease was
  last held by another host since an epoch after the copy's
  (`last_holder != host && since_epoch > epoch`). The last holder's copy
  (#577) and unknown cases (no row, `since_epoch` 0) are kept.
- hostd deletes `do/`, `do.img`, `do.epoch` and the pending approvals of
  each named copy, under the sync lock and the workload's deploy lock,
  only if the workload is still unassigned, idle and the `do.epoch` still
  matches. The bucket is never touched (replicated local copy = cache).
- No grace period: nothing in the issue or code calls for one (the copy is
  unreachable by the #565 rule).

## B: `tw undeploy <w> --purge-storage`

- Chose a flag on `tw undeploy` over a new `tw storage rm`: it sits next to
  `--forget` (same confirm/undeploy-first flow, same `--yes`), the storage
  it deletes is exactly what a plain undeploy keeps (#577), and a new
  top-level noun for one command would be the only thing in it.
  `--forget` and `--purge-storage` are mutually exclusive (forget already
  deletes the storage).
- API `DELETE /v1/tenants/{id}/workloads/{workload}/storage`
  (`PurgeWorkloadStorage`), `409 workload_running` / `404 unknown_workload`,
  audited `workload_storage_purge`.
- Store: `do_storage_purges` (migration `202612130000_do_storage_purges`),
  one row per host a deployment ran on, delivered as heartbeat
  `purgeDOStorage` until reported `purgedDOStorage`; hostd
  (`hostd/dostoragepurge.go`) deletes `do/`, `do.img`, `do.epoch`, pending
  approvals and the bucket scope.
- Deploy waits for live hosts with `features.DOStoragePurge`
  (`409 storage_purging` after 20 s); a purge pending once the workload
  has a newer deployment is dropped (an offline host's old copy is then a
  stale copy for A).

## Not done

- Storage size per workload per host in `tw ls --all`: needs hosts to
  report sizes for workloads they don't run, mgmt to keep them, and the
  `tw ls --json` shape to change. Not straightforward; follow-up.

## Tests

All on 2026-12-12, branch merged with origin/master (fa305a57):

- `make lint`: ok
- `make test`: ok (local; mbp unreachable)
- `make test-pg`: ok
- `make e2e-placement`: ok
- `make e2e-upgrade`: ok (changes-check: schema-expand, protocol)
- `make changes-check`: ok
