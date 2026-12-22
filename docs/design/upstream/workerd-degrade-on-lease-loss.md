# workerd: degrade instead of exit when a cluster node loses its lease

For [#696](https://github.com/rosskukulinski/tailworks/issues/696) (the
maintainer chose this option over splitting each workload into two workerd
processes). The change is commit
[f342408](https://github.com/rosskukulinski/tailworks-workerd/commit/f34240802a63be32e8a6aeff60191846d2430fb4) on
[`patched/v1.20261217.1`](https://github.com/rosskukulinski/tailworks-workerd/tree/patched/v1.20261217.1) in the fork
(see the [README](README.md)).

## Why tailworks needs it

tailworks runs one workerd per workload: the platform worker, the tenant's
stateless Worker and its Durable Objects in one process. With replicated
DO storage (ADR-056) that process runs in cluster mode, and a bucket stall
of about 11 seconds makes it exit (`cli_exit(1)` in the fence), taking the
stateless Worker down with it. ADR-028 promises that stateless Workers keep
serving through outages of the stateful layer.

## What the patch does

A new `ClusterConfig` field, `degradeOnLeaseLoss` (default `false`, so
nothing changes unless it is set). With it, once the lease thread decides
to fence:

1. The fence asks the loop thread, over a channel, to degrade, and waits
   for its answer, at most until the time the exit itself needs
   (`degrade_wait`: the lease's remaining time less `FENCE_SLACK` and
   `FENCE_LOG_WAIT`).
2. On the loop thread, `ClusterNode::degrade` marks the node as left,
   calls `Cluster::degrade` (claims nothing more, lists no peers, compacts
   nothing, writes nothing to the bucket), refuses peers' sessions, and
   aborts every actor of every clustered namespace with an error that says
   the instance left the cluster.
3. From then on, `ActorNamespace::resolve` and `require_lease` fail every
   Durable Object request at once with that error.
4. If the loop does not answer in time (stuck in a long turn), the fence
   exits as before. So the safety argument is unchanged: either the loop
   has stopped every object before the lease can expire, or the process is
   gone.

Peers take the node's objects over once its lease expires, exactly as
after an exit. The node does not rejoin: a supervisor restarts it once the
bucket answers. Rejoining in-process (a new node id, fresh state) could be
a follow-up.

## Tests

- `cluster` crate: `a_degraded_node_claims_nothing_and_leaves_its_record_to_lapse`
  (`cluster-test.rs`).
- server crate: `a_degrading_instance_leaves_the_exit_its_time`
  (`cluster-test.rs`), the bound on the loop's answer.
- tailworks: `TestUpstreamBucketOutageDegrades` (`e2e/docluster/upstream_test.go`)
  pauses the bucket under a real workerd built with the patch and checks
  that the stateless route answers throughout, past the lease, and that a
  Durable Object request fails fast.

What was run is in `status/workerd-cluster-upstream-696.md`.

## Issue text (reference)

> **Title:** Cluster mode: let an instance that loses its lease keep serving
> stateless Workers instead of exiting
>
> When a cluster instance can't keep its lease (the bucket stops answering
> for longer than a renewal's bounds, about 8 s, or its clock drifts), the
> fence calls `cli_exit(1)` (`server/server/cluster.rs`, `ClusterNode::new`).
> That is the right call for the Durable Objects: the node must stop serving
> them before peers may take them over. But it also takes down everything
> else in the process. A process that serves stateless Workers next to
> replicated Durable Objects loses all of them for the length of a bucket
> outage plus a restart, although none of them needs the bucket.
>
> Measured with a paused S3-compatible bucket at default timings: the
> instance exits 11.2 s into the stall, and its stateless route goes down
> with it.
>
> The alternative, running the stateless Workers in a second process and
> reaching the objects over a service binding, works but doubles the
> processes per app and moves every DO binding across a process boundary.
>
> **Proposal:** an opt-in `ClusterConfig.degradeOnLeaseLoss`. With it set, the
> fence asks the event loop to stop every Durable Object the instance runs
> (failing their requests in flight) and to fail later DO requests at once;
> the instance stays up and keeps serving everything else. Peers take its
> objects over once its lease expires, as they would after an exit. If the
> loop doesn't answer before the lease runs out (a loop stuck in a turn),
> the instance exits as today, so the guarantee that no two nodes serve an
> object is unchanged. The instance doesn't rejoin; its supervisor restarts
> it once the bucket answers.

## Pull request text (reference)

> **Title:** Keep serving without Durable Objects when a cluster node loses
> its lease
>
> With `cluster.degradeOnLeaseLoss`, an instance that can't keep its lease
> stays up instead of exiting: its event loop stops every Durable Object it
> runs and fails every later request for one at once, while its stateless
> Workers keep serving. Peers take its objects over once its lease expires,
> as after an exit. The default is unchanged.
>
> **How it stays safe.** The lease thread still decides when to fence. With
> the setting, the fence first asks the loop thread to degrade, over a
> channel, and waits for the answer only until the exit's own share of the
> remaining lease (`degrade_wait`). A loop that answers has aborted every
> actor of every clustered namespace (`ActorNamespace::abort_all`), and
> `resolve` and `require_lease` refuse from then on, all before the lease
> can expire. A loop that doesn't answer in time, such as one stuck in a
> turn, can't stop what it runs, so the process exits as before.
>
> The degraded node writes nothing more to the bucket: no renewal, no
> listing, no compaction (`Cluster::degrade`). Captured frames the bucket
> lacks were never acknowledged; a peer that takes an object over restores
> what the bucket holds. `GET /ready` answers 503 (the node is draining as
> far as claims go), and peers' sessions are refused, so they look for the
> objects elsewhere.
>
> **Not in this PR:** rejoining in-process once the bucket answers. That
> needs a new node id and fresh per-object state; restarting the process
> does both.
>
> **Testing**
>
> - New: `a_degraded_node_claims_nothing_and_leaves_its_record_to_lapse`
>   (cluster crate), `a_degrading_instance_leaves_the_exit_its_time`
>   (server crate).
> - Existing cluster, server and CLI tests pass.
> - End to end, against a paused S3-compatible bucket at default timings:
>   the instance left the cluster 10.6 s into the stall and stayed up; its
>   stateless route answered all 349 probes (every 100 ms) through the
>   outage and 25 s past it; a DO request failed in 30 ms with "Durable
>   Objects are unavailable on this instance: it left the cluster, as its
>   lease cannot be kept: renewal timed out"; after the bucket came back, a
>   restarted instance on the same disk served every acknowledged write.

## The tailworks side

Built with [ADR-patched-workerd](../adr/patched-workerd.md) (2026-12-20):
releases ship the patched workerd as `bin/workerd-cluster`, and hostd sets
the option when the binary has it (`hostd/workerdcluster.go`). What that
took:

1. `hostd/gen/cluster.go`: `degradeOnLeaseLoss = true` in the cluster
   section.
2. hostd: a degraded workerd doesn't exit, so hostd notices it (its
   cluster port's `GET /ready` stops answering 200 and its log has the
   degrade line), reports `bucket_unreachable`, and restarts it with
   SIGTERM once the bucket answers again.
3. `TestUpstreamBucketOutageDegrades` runs whenever the workerd under test
   has the change, and `TestBucketOutage/hostd_and_tw_status` asserts that
   the stateless route answers through the outage when hostd's workerd
   has it.
4. `docs/do-replication.md`: the outage is no longer a known limit
   ("Bucket outages and crashes").
5. The rebase to v1.20261217.1 met workerd's `--multithreaded` mode, whose
   worker threads run Durable Objects the coordinator's loop can't stop:
   with worker threads, a node that loses its lease exits as before.
