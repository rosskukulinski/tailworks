---
kind: feature
upgrade: []
---
KV namespaces and D1 databases in a workload whose Durable Object storage
is replicated to a bucket (`-do-bucket`) now leave mgmt's journal
(ADR-060). Each store hands over once: it catches up with the journal,
retires it, and from then on commits only to its own Durable Object
storage, which is in the bucket before a write is acknowledged. mgmt is off
their write and read path, and a D1 write runs once instead of a trial run
plus an apply. Without a bucket nothing changes.

R2 bucket indexes, stores of workloads with replicas, and stores in
workloads that stay on local disk keep journaling. `tw kv key get/list/put`
don't work on a handed-over namespace yet (`store_replicated`); `tw d1`
commands do. See docs/do-replication.md, "KV namespaces and D1 databases".
