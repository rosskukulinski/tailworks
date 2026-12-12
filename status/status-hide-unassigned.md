# status-hide-unassigned

Issue #835: `tw status` listed undeployed workloads as `✗ stopped · lease revoked`
until hostd restarted.

## Done

- `hostd/statusunassigned.go`: after each successful assignment sync the host
  records which of its workloads the sync no longer listed; `Host.Status()`
  leaves out those that are not live. The `h.workloads` entry stays (deployMu,
  cron seed, DO epoch, approvals). Before the first sync nothing is hidden; a
  workload fenced on heartbeat loss is still assigned, so it stays listed.
- Covers `tw status` text, `tw status --json` and the joined-host view (all read
  `Host.Status()`). Schema description and docs/cli-json.md updated.
- Tests: `TestStatusLeavesOutUndeployed` (real mgmt: deploy two, undeploy one,
  it leaves the status; heartbeat loss fences the other, still listed as
  stopped · heartbeat lost; fails without the fix), `TestDropStatusUnassigned`.
