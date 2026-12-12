---
kind: feature
upgrade: [schema-expand, protocol]
---
mgmt can now retire a platform store's journal: the groundwork for KV
namespaces and D1 databases living in replicated Durable Object storage
when the operator brings a DO bucket (ADR-060). Nothing retires a journal
yet; the store object that will do it comes in a later release.

A retired store's journal answers `store_replicated` to reads and appends,
from hosts and admins, and a host that meets it refuses the store's reads
and writes instead of serving its local copy. Only KV and D1 stores of a
workload without replicas can retire (`store_not_replicable` otherwise).
The first retire raises the database's minimum tw-mgmt version, so an
older tw-mgmt refuses to start rather than serve a retired journal, and a
retire is refused while an older tw-mgmt replica is live. `GET …/stores`
shows `retired`. New audit kind `store_retire`.
