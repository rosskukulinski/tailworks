Last update: 2026-12-10 15:10 PT. S10 storm kills get a 30 s client timeout (#788): a harness timeout, not a long lock hold.

# mm-killstorm-788: e2e-multimgmt S10 KillStorm I8 (issue #788)

## Question: lock held across slow work, or only the harness timeout?

The harness timeout. From the code:

- The mgmt chain's head row (`audit_heads ... FOR UPDATE`) is taken only
  inside `SQLStore.appendAuditTx`, which `DrainAuditIntent` and
  `AppendAudit` run in their own short transaction: delete the outbox row,
  lock the head, read the object's workload, insert the record (and its
  `audit_workloads` row), move the head, commit. No network call, no device
  delete, no per-object loop runs under it. (`PruneAudit` also takes it,
  but retention is off by default and in the harness.)
- `Mgmt.Kill` does its slow work outside that lock: the per-object kill
  write (whose intent goes to `audit_outbox`, no head lock), the host
  pushes, custody delete, the device delete (`-device-delete-delay 0` in the
  harness, so synchronous) and only then `recordIntent` (amend + drain).
- So a cascade kill of N objects does N sequential short appends, each
  queued with every other append in the cluster on one row. 12 overlapping
  cascade kills (4 trees x 3 replicas) plus the background workload's
  appends queue there. The lock waits in `postgres.log` are that queue;
  when the runner stalls (CPU or fsync) the whole queue stalls with it,
  which is why all three replicas timed out at the same instant.
- A real burst of `tw kill --cascade` behaves the same: latency grows with
  tree size and concurrent appends, not with a lock held across slow work.
  The append itself is already the only serialised part.

## Change

`e2e/multimgmt`: S10's storm-kill DELETEs use `stormClient` (the replica's
transport, `stormKillTimeout` = 30 s) instead of the shared 5 s client,
with a comment saying why. `callAs` now wraps `callWith(hc, ...)`.

## Tests

- Baseline (origin/master, no change) under load (12 `yes` busy loops on
  mini, load 24 to 83): `make e2e-multimgmt TW_MM_SEED=2
  MM_RUN=TestMM_S10_KillStorm` passed 2/2, I8 0.00%; storm-kill p99 848 /
  343 ms, max 854 / 402 ms. The failure didn't reproduce; it needs a
  multi-second stall.
- With the change, same load (load 14 to 39): the same command passed 5/5
  in a row, I8 0/2694, 0/2893, 0/3014, 0/2885, 0/2887 (0.00%); storm-kill
  max 482, 45, 1098, 85, 48 ms. None came near 5 s, so these runs show
  the margin under steady load, not a reproduced stall.
- `make test` (on mbp via mbp-test.sh): failed only in
  `TestUpgradePlanGolden` (cmd/tw) and `TestFenceClosesOpenWebSockets`
  (hostd); both pass rerun locally, and neither builds the
  `e2emultimgmt`-tagged files this branch changes.
- `make lint`: everything up to `vulncheck` passes (gofmt, vet,
  staticcheck); `vulncheck` fails on Go 1.27.4 stdlib advisories fixed in
  1.27.5 (go.mod pins 1.27.4), unrelated to this change. `go vet -tags
  'e2emultimgmt e2ereal' ./e2e/multimgmt/...` ok. `make changes-check` ok.
