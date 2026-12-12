---
kind: feature
upgrade: [schema-expand, protocol, cli-json]
---
`tw store rejournal <d1|kv|r2> <name>` rebuilds mgmt's journal of a store
that handed over to replicated Durable Object storage from its live copy,
and pins the store to journaling (ADR-060). It is the way back before
turning a DO bucket off: a host without the bucket then serves the store
from mgmt's journal instead of refusing it. `--release` removes the pin, so
the store hands over again. Audited as `store_rejournal` and
`store_rejournal_release`.
