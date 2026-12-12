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
offline does it when it comes back. The workload's D1, KV, R2 and Queues
stores, its secrets and its policy stay. The API is
`DELETE /v1/tenants/{id}/workloads/{workload}` (`409 workload_running`
while it runs), audited `workload_forget`. A deploy of a just-forgotten
name waits until the live hosts have deleted the old storage
(`409 workload_purging` after 20 s).

Operator action: none. Upgrade mgmt first, as always. A host from before
this release ignores the purge until it is upgraded; it doesn't hold up a
new deploy of the name.
