Last update: 2026-12-17 PT. mgmt checks workload names with one rule (workloadNameErr) in every handler; `direct` skips the spec validator again (#1138).

# fix-workload-rule-1138

Issue #1138, a follow-up to #1133 (#1129).

## What changed

- **Handlers**: every `validName` call that checked a workload name now
  calls `workloadNameErr` (`mgmt/workload_rule.go`), the same rule as
  hostd's `bundle.ValidWorkload` (`^[a-z0-9][a-z0-9-]{0,40}$`). Same
  400 `bad_request`; the message now states the real rule instead of
  "DNS label, ≤63". Call sites: `d1Host` (d1.go), `logSources` (logs.go),
  `previewDeployments` and `promoteRequestFor` (preview.go),
  `SetWorkloadExposed` (public.go), `authorizeQueue` (queues.go),
  `rollbackTarget` (rollback.go), `checkSecretScope` (secrets.go),
  `ServiceBindingTarget` (servicebind.go), `storeScope` (stores.go).
- **Left on `validName`** (not workload names): the preview alias
  (preview.go, also capped at 20; the full preview name is then checked
  with `workloadNameErr`) and team name prefixes (`validNamePrefix`,
  teams.go). So `validName` stays, with a comment saying it is not the
  workload rule.
- **`direct` test helper** (mgmt/api_test.go): it turns the validator off
  again (`Server.specValidationOff`), which is what its comment said and
  what most callers expect (each checks the handler's own refusal of a
  spec-invalid input, e.g. "the spec forbids epoch 0; the server still
  refuses it"). Since #970/#1045 put the validator inside
  `Server.Handler`, those callers had been passing on the validator's
  refusal instead. With the validator off, all of them still pass, so the
  handlers do refuse those inputs. Three callers test the validator's own
  refusal (they check its message or a format only the spec checks) and
  failed with it off; they now use the new `directSpec` (validator on):
  `TestRemovedMintModes` (wifClientID), `TestV1TenantPatchAndETag`
  (immutable tailnet), `TestAPIAuditIngestClampsTS` (ts not a
  date-time). `TestStoresLimits`'s long-ckey check also uses `directSpec`,
  as its point is that the append body is exempt from the validator.
  #1133's `noSpec` is folded into `direct`.
- Comments on `Server.specValidationOff` and in `validateSpec` no longer
  say benchmarks are the only user.

## Tests

- `TestWorkloadNameRuleOutsideDeploy` (new): for all ten handlers above,
  a 42-character workload name and `-lead` are refused by the handler
  (validator off) with 400 bad_request stating the rule. Checked that it
  fails without the fix (logs and rollback reverted: 4 failures).
- `go test ./mgmt -count=1`: pass.
- Merged origin/master, then `make lint test`: pass (exit 0).
- `make changes-check`: ok (no upgrade-relevant paths changed), so no
  `changes/` fragment.
- `make test-pg`: not run, the store isn't touched.

## Notes

- `hostd/logs.go`'s `logWorkloadRe` is still `{0,62}` and its comment
  says it is "the mgmt API's workloadName"; the API's pattern is now
  `{0,40}`. Harmless (mgmt refuses longer names first) but stale; left
  for a follow-up, as it is outside mgmt.
- Existing `// workloadname.go (#1129)` comments in mgmt point at a file
  that is actually `workload_rule.go`; left alone (hotspot files).
