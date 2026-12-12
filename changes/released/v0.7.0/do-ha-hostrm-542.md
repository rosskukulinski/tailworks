---
kind: fix
upgrade: [protocol]
---
`tw host rm --force` no longer kills a workload whose Durable Objects are
replicated to a bucket. It moves it to another host on the same bucket
first, the way `tw host drain` does, and reports it as moved. Before, the
workload stopped and, with its host gone, automatic failover never picked
it up again. If it can't move (no other live host on that bucket, or a
silent host's lease hasn't expired yet), nothing is removed: the command
fails with `host_workloads_unmoved` and the host stays cordoned.
`DELETE /v1/hosts/{id}?drain=true` gains `moved` in its result and the
`host_workloads_unmoved` error code.
