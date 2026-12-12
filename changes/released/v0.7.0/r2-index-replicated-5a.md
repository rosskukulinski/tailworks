---
kind: feature
upgrade: [protocol]
---
R2 bucket indexes now hand over to replicated Durable Object storage too,
like KV namespaces and D1 databases (ADR-060). `tw r2 object ls` and the
`fs` backend's blob sweep ask the index on the workload's host once it has
handed over; a sweep whose question can't be answered deletes nothing.
R2 object bytes stay on the configured `-r2-backend`.
