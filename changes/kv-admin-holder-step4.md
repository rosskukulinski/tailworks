---
kind: feature
upgrade: [protocol]
---
`tw kv key get`, `list`, `put` and `rm` work on a KV namespace that was
handed over to replicated Durable Object storage (ADR-060): they now go to
the namespace's Store object on the workload's host, as `tw d1` commands
do, so the workload has to be running. Journaled namespaces are read and
written through mgmt as before.
