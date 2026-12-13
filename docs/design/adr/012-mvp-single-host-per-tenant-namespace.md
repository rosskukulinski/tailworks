# ADR-012: MVP is single-host per tenant namespace; v1 adopts upstream workerd cluster via public hooks

**Date:** 2026-11-07
**Status:** Amended (2026-11-16, 2026-12-11, 2026-12-12 and 2026-12-13; see below).
Accepted 2026-11-07; async backup not built, see [#38](https://github.com/rosskukulinski/tailworks/issues/38). Amended 2026-11-16:
the single-host MVP is built (one host holds a namespace's lease, ADR-011 and
ADR-028), but DO storage is a host-local directory with no encrypted backup,
no `stord`, and no per-namespace restore. A host that is lost takes its namespaces'
Durable Object storage with it (KV, D1 and R2 indexes are journaled in
mgmt, ADR-044, and Queues live in mgmt, ADR-039); back up the state directory
([INSTALL.md](../../INSTALL.md#back-up-and-restore)).
Amended 2026-12-11: with a DO bucket the operator brings, DO storage is
replicated by workerd's cluster mode, the "v1" of this decision
([ADR-056](056-do-replication.md)), and KV, D1 and R2 indexes move off
mgmt's journal onto it ([ADR-060](060-platform-stores-off-mgmt.md)).
OPS-1 (a bucket stall exits workerd) is a known limit there
([#696](https://github.com/rosskukulinski/tailworks/issues/696)). Without a
bucket the amendment above still holds. What lives where:
[INSTALL.md](../../INSTALL.md#what-is-durable-where).
**Context:** OPS-1: workerd's cluster exits on bucket stalls of 8–12 s. OPS-6: no re-homing. OSS-3: its private layout is about to change, because celld is merging in.
**Decision:** The MVP uses stock single-process DO storage with async encrypted backup. v1 is gated on upstream hooks: an ownership-change event, degrade-instead-of-exit, and re-homing.
**Amendment (2026-12-12, ADR review, issue #919):** The MVP shipped without
the async encrypted backup this decision names, and bucketless installs never
got it: a lost host loses its namespaces' Durable Object storage since the
last `tw backup` (the 2026-11-16 note above). The v1 gate ("upstream hooks")
was dropped: ADR-056 adopted workerd's cluster mode as shipped, so v1
inherits the OPS-1 stall exit this decision said v1 must wait for
([#696](https://github.com/rosskukulinski/tailworks/issues/696)).
**Consequences (added 2026-12-12):** Two durability stories, stated in
[INSTALL.md](../../INSTALL.md#what-is-durable-where): with a DO bucket, RPO 0
and automatic failover for stateful workloads; without one, host-local disk
and manual backup.
**Amendment (2026-12-13, issue #905, decided by the maintainer):** The
manual backup is per machine, and a fleet has no single backup. `tw backup`
covers the machine it runs on: on the mgmt machine the control plane and
that machine's `hostd/` (the Durable Object storage and fs R2 bytes of the
workloads placed there); on a host joined with `tw up --join`, that host's
`hostd/` alone. An operator with several hosts runs `tw backup` on each of
them and keeps the backups together; `backup.json` in each names the
workloads it holds, and a joined host's backup goes back with `tw restore`
on that host (by hand until
[#1063](https://github.com/rosskukulinski/tailworks/issues/1063)), with
tailworks stopped there ([INSTALL.md](../../INSTALL.md#several-hosts)). A
mgmt-driven fleet backup (one run that asks every host for its `hostd/`
backup, with a fleet manifest) waits for a second multi-host operator. With
a DO bucket, process-tier workloads' Durable Objects and their KV, D1 and R2
indexes are in the bucket on every host (ADR-056, ADR-060), and the bucket
is what to back up; microVM volumes and Node.js data directories stay
outside `tw backup` on every host, as the 2026-11-16 note says.
