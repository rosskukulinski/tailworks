---
kind: feature
upgrade: [schema-expand, protocol]
---
The control plane's heartbeat load no longer grows with what a host runs
(issue #898). A host's heartbeat used to cost mgmt one store statement
per deployment for its status, one per lease to renew it, and then, every
second, a listing of its assignments that read one lease per deployment
and several rows more: 17 statements a second for a host with one
workload, 80 with ten. A heartbeat is now 10 statements whatever the host
runs (its statuses in one, its lease renewals in one), and it answers an
`assignmentsVersion` that changes exactly when the host's assignments do,
so a host lists them only then, every 10 heartbeats as a safety net, and
when a push or a failed heartbeat asks. Looking a host up by its tailnet
node is one indexed read instead of a scan of every host. Two indexes are
added (`hosts(node_id)`, `deployments(host_id, created_at)`).
`docs/limits.md` "Control plane" has the measurements, `make bench` runs
them, and `GET /metrics` counts the listings
(`tw_platform_assignments_lists_total`).

Operator action: none. Upgrade mgmt first, as always: a host from before
this release lists its assignments every heartbeat, as it did; a new host
against an older mgmt does the same.
