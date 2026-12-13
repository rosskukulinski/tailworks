# ADR-011: Leases as conditional writes on a durable store; stateless controller replicas; no Raft

**Date:** 2026-11-07
**Status:** Accepted.
**Context:** OPS-2: one Raft group per region meant losing quorum took out every tenant, with no backup. OPS-9: A's mgmt plane had no HA.
**Decision:** Per-object leases with epoch fencing are stored with S3 conditional writes or in Postgres. `tw-mgmt` replicas are stateless. When the store is unreachable, placement freezes (fail-static) rather than going down.
**Consequences (added 2026-12-12, from the 2026-12 ADR review):** Built on
Postgres or SQLite, never S3 (ADR-028 made the database the lease clock).
mgmt replicas are stateless; the multi-replica chaos suite (`e2e/multimgmt`)
finds races but no split-brain write, and fail-static works. The cost is a
30 s loss of availability for every stateful workload in any mgmt outage,
and a fence that has to be re-derived for each new state holder (locks,
queues, cron, cluster mode: ADR-065, ADR-039, ADR-066, ADR-056).
