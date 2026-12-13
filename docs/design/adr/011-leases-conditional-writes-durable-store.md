# ADR-011: Leases as conditional writes on a durable store; stateless controller replicas; no Raft

**Date:** 2026-11-07
**Status:** Amended (2026-12-12, by [ADR-mgmt-replicas](mgmt-replicas.md); see the amendment under the decision). Accepted 2026-11-07.
**Context:** OPS-2: one Raft group per region meant losing quorum took out every tenant, with no backup. OPS-9: A's mgmt plane had no HA.
**Decision:** Per-object leases with epoch fencing are stored with S3 conditional writes or in Postgres. `tw-mgmt` replicas are stateless. When the store is unreachable, placement freezes (fail-static) rather than going down.
**Amendment (2026-12-12, [ADR-mgmt-replicas](mgmt-replicas.md), issue #897):** "Stateless" is
built in the sense ADR-mgmt-replicas records: no replica holds state the
store can't overrule, but replicas keep caches, and every replica serves
the API and runs the background work (reaper, mints, DO failover). Each
contended action has one winner, decided by a conditional write or a row
lock in the store; work that must run on one replica at a time takes a
store lease named for it (warm-pool refills, upgrade-run steps). Leases
are in Postgres or SQLite, timed by the database's clock (ADR-028). The
replica registry, the shared-custody check and the audit outbox are that
ADR's too. The decision text above stands.
**Consequences (added 2026-12-12, from the 2026-12 ADR review):** Built on
Postgres or SQLite, never S3 (ADR-028 made the database the lease clock).
mgmt replicas are stateless; the multi-replica chaos suite (`e2e/multimgmt`)
finds races but no split-brain write, and fail-static works. The cost is a
30 s loss of availability for every stateful workload in any mgmt outage,
and a fence that has to be re-derived for each new state holder (locks,
queues, cron, cluster mode: ADR-065, ADR-039, ADR-066, ADR-056).
