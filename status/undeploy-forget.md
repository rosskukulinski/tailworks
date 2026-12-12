Last update: 2026-12-12 PT. `tw undeploy --forget` (issue #840) built; PR open.

# undeploy-forget

`tw undeploy <workload> --forget [--yes]` forgets a workload: its
deployment history and killed/failed objects go, every name it had is
released, and every host that ran it deletes its Durable Object storage
(on disk and, with `-do-bucket`, in the bucket).

## What's built

- **API:** `DELETE /v1/tenants/{id}/workloads/{workload}` (`ForgetWorkload`,
  `admin|tenant:deploy`, `reason` query). Answers `WorkloadForgotten`
  (deployments, objects, hosts). `409 workload_running` while it runs,
  `404 unknown_workload`. Audit kind `workload_forget`; one `purge` per
  object (reason `workload forgotten`).
- **mgmt:** `mgmt/workloadforget.go`, `mgmt/sqlstore_workloadforget.go`,
  migration `202612121200_workload_purges.sql`. One transaction deletes the
  deployments, the listed dead objects and their revocations,
  `workload_cron_last`, `workload_public` and the workload's
  `public_names` claim, and queues a `workload_purges` row per host the
  deployments ran on. Heartbeats deliver them (`purgeWorkloads`), hosts
  ack (`purgedWorkloads`). The tenant purge deletes a tenant's pending
  workload purges.
- **hostd:** `hostd/workloadpurge.go`: stop and drop the workload, forget
  its objects and pending approvals, remove
  `tenants/<t>/workloads/<w>/`, delete the bucket scope
  (`dobucket.Config.DeleteScope`, `hostd/dobucket/purge.go`). Failures
  retry at the next heartbeat. Host feature `workload-purge`.
- **CLI:** `--forget` on `tw undeploy`, guarded by `confirmDestroy`.

## Decisions beyond the issue

- **The lease row stays** (released), instead of being deleted. Deleting
  it would restart the workload's lease epoch at 1, and hosts' DO storage
  records (`do.epoch`, leaseSince) and fencing rely on monotonic epochs
  (`ReleaseLease` keeps the row for that reason).
- **A purge must never touch a new deployment's data.** A deploy of a
  just-forgotten name waits (up to 20 s, then `409 workload_purging`) until
  every *live* host with the `workload-purge` feature has acked the
  purge; and once the name has a deployment again, a purge still pending
  (an offline or old host's) is dropped at delivery instead of sent.
  Without this, a host coming back late would delete the new
  incarnation's DO storage in the shared bucket scope, or a same-host
  redeploy could start on the old storage.
- **Replicas** (`replicas` in tailworks.jsonc) aren't forgotten with their
  group; each replica workload can be forgotten by name.

## Tests

See the PR body for the commands run and their results.
