# fix-workload-rule-leftovers

Two leftovers from #1138 (PR #1139):

- hostd's `logWorkloadRe` (`{0,62}`, "the mgmt API's workloadName") is gone. The log, DO storage purge,
  workload purge and store admin paths now use `bundle.ValidWorkload`, the one workload rule
  (`{0,40}`), as mgmt and hostd/gen do. Nothing reachable is lost: no host could ever run a workload
  over 41 characters.
- The `// workloadname.go (#1129)` comments in mgmt point to `workload_rule.go`, where `workloadNameErr` lives.

## Tests

- `make lint`: pass
- `make test`: pass
- `make changes-check`: ok (no upgrade-relevant paths)
