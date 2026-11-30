Last update: 2026-11-29 16:30 PT. Cron's last minute carried across moves (#600, Option 1).

## What

- hostd reports each workload's `cronLast` in its heartbeat (`DeploymentReport.cronLast`, Unix ms).
- mgmt keeps the latest per (tenant, workload) in a new table `workload_cron_last`
  (migration `202611291200_workload_cron_last.sql`, `mgmt/cronlast.go`, `mgmt/sqlstore_cronlast.go`):
  only from the host the deployment is on, only forward, dropped if > 15 min ahead of mgmt's clock;
  removed with the tenant (purge).
- `Assignment.cronLast` hands it to the workload's host; hostd seeds `w.cronLast` from it
  (`hostd/cronseed.go`), never backwards, ignoring a value > 15 min ahead of its clock, and saves it
  to `cron-last.json`.
- e2e/dataplane C1: a cross-host rerun under a clock step now fails, except when a fault hit the first
  host within 5 s of the run (no heartbeat could report it). LOOP.md, ledger C-F4 and
  docs/cron-triggers.md updated.

## Tests

- `go test ./hostd -run 'TestCronSeed|TestCronLast|TestCronDue'`: ok
- `go test ./mgmt -run 'TestStoreCronLast|TestCronLastHandedToNewHost'`: ok
- `go test -tags e2edataplane -run TestCronCheckers ./e2e/dataplane/`: ok (mutation-checked: the
  #600 case fails if the exemption is loosened)
- `make lint`: ok; `make test` (mbp offload): ok
- `make test-pg`: ok (TestStoreCronLast/postgres passes)
- `make e2e-placement`: ok
