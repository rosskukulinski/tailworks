# workerd: a stable cluster node id

For [#697](https://github.com/rosskukulinski/tailworks/issues/697) (option
1: upstream; option 2, hostd releasing the dead node's lease, would depend
on workerd's private bucket layout). The change is commit
[fc4e0ba](https://github.com/rosskukulinski/tailworks-workerd/commit/fc4e0bafdf3594d15907e8a8d62cae87032bbdcc) on
[`patched/v1.20261217.1`](https://github.com/rosskukulinski/tailworks-workerd/tree/patched/v1.20261217.1) in the fork,
after the degrade change (only for the `ClusterConfig` ordinal: see the
[README](README.md)).

## Why tailworks needs it

hostd restarts a crashed workerd in about 0.3 s, but its Durable Objects
answer only about 17.7 s later. Each workerd process gets a new random
cluster node id (`new_node_id` in `server/server/cluster.rs`), so the
restarted process is a new node. The objects' leader records name the dead
one, whose lease still holds, and the new process waits it out: it even
has a special case for "led by this address's previous instance"
(`leadership.rs`). A clean stop (SIGTERM) hands objects off and doesn't
wait.

## What the patch does

A new `ClusterConfig` field, `nodeId`, overridden by the environment
variable `WORKERD_CLUSTER_NODE_ID` (the configs of a cluster's instances
must be identical, and this differs per instance). Empty keeps today's
random id. A non-empty one must have the form of a node id (32 lowercase
hex digits), since peers' CONNECTs sign it.

With a stable id:

1. **The lease record.** The first renewal (`Registry::renew`) finds the
   record the previous process left under the id, live or not, and
   replaces it at the version it read, instead of fencing. Only the first
   renewal does that, and only once; any write by another process after it
   still fences. The record carries `stable: true`, and a listing never
   deletes a stable record as long-expired (a late copy of such a deletion
   could otherwise remove the new process's record).
2. **The objects.** Nothing new: a leader record that names this node, for
   an object this process didn't open, already takes the object over at a
   new epoch (`Cluster::acquire_or_route`, "named open here, but not open
   here"), restoring from the bucket. A write the dead process still had
   in flight can't be acknowledged under the old epoch.
3. **The alarms.** Peers adopt a dead node's alarm index, but this node is
   live again. So `join` inherits the index (`alarms::Index::inherit`):
   each object's earliest entry is scheduled here (in the alarms loop, once
   the namespaces are linked), later duplicates are tidied away, and the
   new process's entry sequence numbers continue the old ones.

The contract, in the field's documentation: a supervisor starts a process
under an id only once the last process under it has exited (hostd restarts
the process it reaped; a Kubernetes StatefulSet's ordinal works the same
way). If two run at once anyway, the earlier one's next renewal fences it
within a few seconds; until then it could serve stale reads, but its
writes can't be acknowledged.

## Tests

- `cluster` crate: `a_stable_node_id_takes_its_record_over_once`,
  `a_listing_keeps_a_stable_ids_record` (`registry-test.rs`),
  `a_restarted_stable_node_inherits_its_index` (`alarms-test.rs`).
- CLI crate: `cluster_node_id_in_environment_overrides_config`
  (`config-test.rs`).
- tailworks: `TestUpstreamCrashRestartKeepsNodeID`
  (`e2e/docluster/upstream_test.go`) kills a real workerd built with the
  patch and restarts it on the same disk under the same id. It checks that
  the object answers well within the lease and that an alarm the dead
  process indexed runs on the new one without any request.

What was run is in `status/workerd-cluster-upstream-696.md`.

## Issue text (reference)

> **Title:** Cluster mode: a restarted instance waits out its own previous
> process's lease
>
> Each `workerd serve` process in a cluster gets a fresh random node id
> (`new_node_id`). When a supervisor restarts a crashed instance, the new
> process is a new node: the Durable Objects the crashed one led can be
> taken over only once its lease expires, up to 20 s, although the
> supervisor knows the old process is gone. (On SIGTERM the instance hands
> its objects off, so only crashes are affected.) Measured: the process is
> back in 0.3 s, its objects answer 17.7 s later.
>
> **Proposal:** an optional stable node id, `ClusterConfig.nodeId` /
> `WORKERD_CLUSTER_NODE_ID`, for supervisors that guarantee at most one
> process runs under an id at a time. A process under the id takes over the
> lease record its predecessor left, so the objects it led are taken over
> at a new epoch on their next request, and it inherits that process's
> alarm index. Without the setting nothing changes.
>
> An alternative we considered: a "this node is dead" release that a
> supervisor (or the new process, given the old id) writes to expire the
> dead node's record. It avoids reusing an id, but the supervisor would
> have to learn each process's random id, and peers would still have to
> adopt the alarms.

## Pull request text (reference)

> **Title:** Let a cluster instance keep a stable node id across restarts
>
> `cluster.nodeId`, or `WORKERD_CLUSTER_NODE_ID` over it, gives an instance
> an identity that outlives its process. A process restarted under it after
> a crash takes over the lease record its predecessor left, so the objects
> that one led are taken over at a new epoch as requests next reach them,
> instead of after the predecessor's lease expires. It also inherits the
> alarms that process indexed, which no peer adopts while the node is live.
> Without the setting, nothing changes.
>
> **Contract.** The supervisor starts a process under an id only once the
> last one exited. If two run at once, the earlier one's next renewal finds
> the record replaced and fences it; until then it could serve stale reads,
> but its writes can't be acknowledged under the new epoch.
>
> **Details**
>
> - `Registry::renew`: only the first renewal of a stable id may replace a
>   record another process wrote, once, at the version it read. Later
>   writes by others fence as before.
> - `NodeRecord.stable`: a listing never deletes a stable record as
>   long-expired. There is one per id however often it restarts, and the
>   deletion's comment relied on ids never coming back.
> - `alarms::Index::inherit`, called from `join`: schedules each object's
>   earliest inherited entry and continues the entry sequence numbers, so a
>   stale entry's deletion never removes a new one.
> - The id must be 32 lowercase hex digits, the form CONNECT auth signs.
>
> **Testing**
>
> - New: `a_stable_node_id_takes_its_record_over_once`,
>   `a_listing_keeps_a_stable_ids_record`,
>   `a_restarted_stable_node_inherits_its_index`,
>   `cluster_node_id_in_environment_overrides_config`.
> - Existing cluster, server and CLI tests pass.
> - End to end, SIGKILL and restart on the same disk under the same id at
>   default timings: the restarted process served the crashed one's object,
>   with every acknowledged write, 88 ms after it started (17.7 s with a
>   random id), and an alarm the crashed process had set ran on the new one
>   without any request to its object.

## The tailworks side

Built with [ADR-patched-workerd](../adr/patched-workerd.md) (2026-12-20):
releases ship the patched workerd as `bin/workerd-cluster`, and hostd sets
the option when the binary has it (`hostd/workerdcluster.go`). What that
took:

1. hostd gives each replicated workload instance a node id (16 random
   bytes, hex), kept in `cluster-node-id` next to its DO directory so it
   survives a hostd restart, and passes it as `WORKERD_CLUSTER_NODE_ID`.
   hostd starts a new workerd only after it reaped the last one, which is
   the contract. A blue/green deploy's new instance, which runs alongside
   the old one, gets a new id.
2. `TestUpstreamCrashRestartKeepsNodeID` runs whenever the workerd under
   test has the change, and `TestHostdRedeployAndCrash` asserts that the
   object answers well within the lease when hostd's workerd has it.
3. `docs/do-replication.md`: the crash wait is no longer a known limit;
   ADR-056 Gap 6 is closed where the patched workerd ships.
