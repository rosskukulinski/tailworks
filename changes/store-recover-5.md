---
kind: feature
upgrade: [schema-expand, protocol, cli-json]
---
`tw store recover <d1|kv> <name> --from-journal` rebuilds a KV namespace or
D1 database that handed over to replicated Durable Object storage from the
journal mgmt retired at the hand-over, for a store whose copy in the bucket
is lost or wrong (ADR-060). The store then holds what it held at the
hand-over. mgmt keeps a retired journal for 7 days, then deletes it (audited
as `store_journal_purge`); after that, recover answers
`store_journal_gone`.

Forcing a replicated workload onto a host without the DO bucket now says
in the placement message and in `--force-takeover`'s help that its
handed-over stores refuse service there.
