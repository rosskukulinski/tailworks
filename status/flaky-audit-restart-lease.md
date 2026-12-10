Last update: 2026-12-09 17:45 PT. Fix the lease_lost flake in TestAuditChainAcrossRestart (#699).

# flaky-audit-restart-lease

## What and why

`TestAuditChainAcrossRestart` (all three subtests) deployed `probe` again
right after `e.Restart()`. The restarted host re-applies the deployment it
ran (deployment A, lease epoch 1). The test's next deploy (B) takes the
workload lease again, at epoch 2. When B landed after A's re-apply had
fetched its secrets (which refreshes the epoch, `deploylease.go`) but
before A's `ensure` of the workload node, and before the host's sync saw
B, the node create went to mgmt at epoch 1 and got `lease_lost`. hostd
marked the workload failed for A, which was still its current deployment,
and `WaitActive` fails fast on any `failed` status.

Fix (test only): after the restart, wait for the host to run A again
(`e.WaitActive("probe", A, 60s)`) before the next deploy. This covers
every subtest, since they share `testAuditChainAcrossRestart`.

## Tests

- Reproduced the CI signature deterministically on the old test by
  injecting delays into hostd (2 s before the workload-node `ensure`,
  4 s holding `syncMu` at the end of `syncAssignments`; not committed):
  all 3 subtests failed with `auditrestart_test.go:94: deploy probe
  failed: workload node: mgmt: lease_lost: ... at epoch 1`. The fixed
  test passed all 3 under the same delays.
- `go test -run TestAuditChainAcrossRestart -count=5 ./hostd/` with 14
  CPU burners running (load average up to 43 on 18 cores): 15/15 subtests
  pass. The old test also passed 15/15 under that load, so the race is
  rare without the injected delays.
