---
kind: feature
upgrade: [schema-expand, protocol]
---
Experimental, opt-in: replicate Durable Object storage (classes, D1, KV,
Workflows) to an S3-compatible bucket you bring, with `tw up --do-bucket
s3://bucket/prefix --do-bucket-credentials <file>` (tw-hostd `-do-bucket`).
Every commit is in the bucket before it is acknowledged, and objects follow a
workload to another host. The bucket's credentials stay in the host agent:
workerd reaches the bucket through a per-workload loopback proxy that keeps it
inside its own prefix. `tw status` and `GET /v1/deployments/{id}`
(`doReplication`) report each workload as `replicated`, `local` (and why) or
`bucket_unreachable`. A bucket outage stops the whole workload, stateless
Worker included, until the bucket answers (docs/do-replication.md). Without a
bucket nothing changes.

Operator action: none. A host's heartbeat gains an optional field that older
mgmt ignores; mgmt adds the `deployment_do_replication` table.
