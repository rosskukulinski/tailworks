---
kind: feature
upgrade: [schema-expand, protocol]
---
Durable Object storage no longer leaks on hosts (issue #834).

- **Stale copies are deleted.** When a workload's lease moves to another
  host, the old host's copy of its Durable Object storage can never be
  served again (#565). Hosts now report, every few minutes, the copies
  they hold for workloads not assigned to them, and mgmt tells them which
  ones the lease has left; the host deletes those (`do/`, `do.img`,
  `do.epoch`). The copy on the host that ran the workload last is kept, so
  `tw undeploy` then a deploy again on the same host still resumes its
  state (#577). With DO replication the local copy is only a cache, and
  the bucket is not touched.
- **`tw undeploy <workload> --purge-storage`** deletes a workload's
  Durable Object storage on every host that ran it (and its replicated
  data in the DO bucket), and keeps everything else: deployment history,
  stores, queues and secrets (`--forget` deletes those too). It undeploys
  the workload first if it still runs and asks first (`--yes` skips the
  prompt, and is required without a terminal). A host that is offline
  does it when it comes back. The API is
  `DELETE /v1/tenants/{id}/workloads/{workload}/storage`
  (`409 workload_running` while it runs), audited
  `workload_storage_purge`. A deploy of the workload waits until the live
  hosts have deleted the storage (`409 storage_purging` after 20 s).

Operator action: none. Upgrade mgmt first, as always. A host from before
this release keeps its copies and ignores the purge until it is upgraded;
it doesn't hold up a deploy.
