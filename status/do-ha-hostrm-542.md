# do-ha-hostrm-542: `tw host rm` moves replicated DO workloads (#542)

Part of #542 (DO storage HA), after the maintainer's decisions on the five
questions left open by phase 3.

## Done

- **`tw host rm --force` (DeleteHost with `drain=true`)** first moves
  stateful workloads whose DO storage is replicated to a host on the same
  bucket, through `DrainHost` with an internal `replicatedOnly` option
  (`mgmt/hostrm.go`), then kills the rest as before. Moved workloads are in
  the result's new `moved` field and the `host_delete` audit counts them.
- **No eligible host:** drain leaves such a workload running on the host
  and reports it refused. Host rm matches: nothing is removed or killed,
  `409 host_workloads_unmoved` with the refusals in `missing.refused`, and
  the host stays cordoned. This also covers a silent host whose lease
  hasn't expired yet (the move is refused with lease_held's message).
- Decisions recorded in ADR-056 ("Decisions on moves and failover") and
  docs/do-replication.md: bucket SSE is enough (no per-tenant key);
  no automatic failover of stateless workloads (they rely on replicas);
  replica groups are skipped by the failover pass (they rely on their own
  replicas); pre-replication local DO data stays local.
- API: `HostDeleteResult.moved`, a named `HostDrainMove` schema, error code
  `host_workloads_unmoved` (docs/errors.md). CLI: `tw host rm` prints moves
  and gives a Fix for the new error; `--force` help updated (docs/cli.md).

## Tests

See the PR's Tests section.

## Still open on #542

- Phases 4–5 (untouched). #696, #697 tracked separately.
