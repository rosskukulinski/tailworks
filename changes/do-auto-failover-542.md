---
kind: feature
upgrade: [protocol]
---
Workloads whose Durable Objects are replicated to a bucket now move with
their objects, and fail over by themselves. When a host stops
heartbeating, mgmt waits for the workload's lease to expire (the host has
fenced itself by then), then redeploys it on another host that uses the
same bucket. Its objects come back from the bucket with every acknowledged
write. The deploy is audited as `tw-failover`. `tw deploy --replace` and
`tw host drain` move such workloads without `--force-takeover` or
`--allow-local-state-loss`.

Each host with `-do-bucket` now advertises a fingerprint of its bucket,
prefix and endpoint (a `do-bucket:…` feature). A replicated workload is
placed only on hosts with the same one, so give every host the same
`-do-bucket` and `-do-bucket-endpoint`. Workloads that keep DO storage on
local disk keep the guarded moves of ADR-028. Until a host runs this
version, its workloads keep them too. See docs/do-replication.md, "Moves
and automatic failover".
