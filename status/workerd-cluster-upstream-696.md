Last update: 2026-12-10 18:00 PT. #696/#697: workerd changes written and tested as reference material; guarded e2e tests in tailworks.

# workerd cluster mode: degrade on lease loss (#696), stable node id (#697)

## Upstream state

The pin is workerd v1.20261208.1; the latest release is v1.20261209.1.
Neither, nor workerd `main` on 2026-12-10, has either change: a fence
still calls `cli_exit(1)` (`server/server/cluster.rs`), and every process
still gets a random node id (`new_node_id`). The only cluster commits since
the pin add an Azure bucket and move the alarm scheduler. An open
upstream issue (cloudflare/workerd#9043) asks for configurable lease
timings, which is a different change. Bumping the pin would not help.

## What this branch adds

- `docs/design/upstream/`: two workerd patches against v1.20261208.1 and,
  for each, what it does, why tailworks needs it, issue and pull request
  text, and the tailworks follow-up if a workerd release gains the change.
  Reference material only: nothing was posted to cloudflare/workerd.
  - `workerd-degrade-on-lease-loss`: `ClusterConfig.degradeOnLeaseLoss`.
    The fence asks the loop thread to stop every Durable Object and stay
    up; a loop that doesn't answer before the exit's share of the lease
    exits as before.
  - `workerd-stable-node-id`: `ClusterConfig.nodeId` /
    `WORKERD_CLUSTER_NODE_ID`. The first renewal takes over the record a
    predecessor left; objects are taken over at a new epoch through the
    existing "named here, not open here" path; the alarm index is
    inherited; stable records are never deleted as long-expired.
- `e2e/docluster/upstream_test.go`: `TestUpstreamBucketOutageDegrades`
  (#696's "done when") and `TestUpstreamCrashRestartKeepsNodeID`. They run
  only with `TW_WORKERD` naming a workerd built with the patches and
  `TW_DOC_UPSTREAM=degrade,node-id`; otherwise they skip.
- `docs/do-replication.md`: the two known limits point at the write-ups.

## Tests

workerd, built here with bazelisk (macOS, Command Line Tools; the full
binary including V8 took about 12 minutes cold), patches applied to
v1.20261208.1 in `~/dev/workerd`:

- `bazelisk test //src/workerd/server/cluster:cluster_test
  //src/workerd/server/cluster/logic:cluster-logic_test
  //src/workerd/server:workerd-cli_test
  //src/workerd/server/server:workerd-server_test`: all pass (cluster 225,
  server 226, CLI 195 tests), including the 6 new ones.
- `bazelisk build //src/workerd/server:workerd`, then against that binary:
  `TW_WORKERD=… TW_DOC_UPSTREAM=degrade,node-id go test -tags e2edocluster
  -run TestUpstream ./e2e/docluster/`: both pass.
  - Degrade: left the cluster 10.6 s into a paused bucket and stayed up;
    0 of 349 stateless probes failed, through the outage and 25 s past
    it; a DO request failed in 30 ms with "Durable Objects are unavailable
    on this instance: it left the cluster, as its lease cannot be kept:
    renewal timed out"; after the bucket returned, a restarted instance
    served all 10 acked writes.
  - Stable node id: after SIGKILL and a restart on the same disk under the
    same id, the object answered 88 ms after start with all 10 writes
    (17.7 s measured with a random id, TestHostdRedeployAndCrash), and an
    alarm the dead process set ran on the new one with no request.

tailworks:

- `make lint`: pass (first run hit a staticcheck cache race with another
  worktree; rerun passed).
- `make test`: pass.
- `make e2e-do-cluster` (pinned workerd): not completed. A first run was
  cut off when the session restarted; the rerun hung in the first test's
  RustFS start because the local Docker daemon stopped answering
  (`docker info` times out), then hit the 15 m timeout. The branch adds
  no shared e2e code: one new file whose two tests skip against the
  pinned workerd (checked: `go test -tags e2edocluster -run TestUpstream`
  skips both), and both passed under Docker against the patched workerd.

## Left to do (if a workerd release gains the changes)

Listed per change in its write-up: bump the pin, set
`degradeOnLeaseLoss` in `hostd/gen/cluster.go` and teach hostd to restart
a degraded workerd once the bucket answers, give each instance a persisted
`WORKERD_CLUSTER_NODE_ID`, drop the test guards, and drop the two known
limits.
