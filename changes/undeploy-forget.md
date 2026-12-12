---
kind: feature
upgrade: [schema-expand, protocol]
---
`tw undeploy <workload> --forget` removes a workload you're done with
(issue #840). It undeploys the workload if it still runs, asks first
(`--yes` skips the prompt, and is required without a terminal), then
deletes its deployment history and its killed and failed objects, releases
every name it had, and has every host that ran it delete its Durable
Object storage (`tenants/<tenant>/workloads/<workload>/`, and its
replicated DO storage in the bucket with `-do-bucket`). A host that is
offline does it when it comes back. Its data goes too: its D1, KV and R2
stores (journals, data keys and R2 blobs), the queues it declared that no
other workload declares (with their messages), its secrets and its DO
volume key. A replica group's stores are the base workload's, so
forgetting a replica (`<w>--r<n>`) keeps them. Only the audit log stays,
with a `store_delete`, `queue_delete` and `secret_delete` record for each.
The API is `DELETE /v1/tenants/{id}/workloads/{workload}`
(`409 workload_running` while it, or a replica or preview of it, runs),
audited `workload_forget`. A deploy of a just-forgotten
name waits until the live hosts have deleted the old storage
(`409 workload_purging` after 20 s).

Operator action: none. Upgrade mgmt first, as always. A host from before
this release ignores the purge until it is upgraded; it doesn't hold up a
new deploy of the name.
