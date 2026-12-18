Last update: 2026-12-17 PT. Issue #1129: tw and mgmt check the workload name with hostd's rule; FuzzParse runs again.

# fix-workload-name-1129

Implements the maintainer decision on #1129 (option 2): `bundle.Parse`
stays permissive, and the CLI and the mgmt API check the workload name
with `bundle.ValidWorkload` (`^[a-z0-9][a-z0-9-]{0,40}$`).

## What changed

- **CLI** (`cmd/tw/appworkload.go`): `checkWorkload` is the one check.
  `loadApp` runs it as `appNameErr` on the name it picks, so `tw deploy`,
  `tw dev`, `tw policy`, `tw types`, approvers, and the data commands that
  take the app's workload all fail before building or uploading. The
  error names the source (`wrangler.jsonc "name"`, `tailworks.jsonc
  "name"`, `--name`, or the directory), the rule, and the fixes: rename it
  there, or `tw deploy --name` / `--workload`. The data commands add their
  own `--workload` fix (`appWorkloadErr`). `--workload` values in d1, kv,
  r2, secret and store use the same helper instead of five copies of
  `workloadLabel(w) != w`.
  - Before, `loadApp` compared the name with `workloadLabel`, which caps
    at 40, so a 41-character name was refused even though hostd accepts
    it. Now it's accepted. The default tag `tag:tw-wl-<name>` for an app
    without tailworks.jsonc (and the approvers' tag) uses the name as is,
    so `defaulttags.go` and `defaultTwConfig` agree for 41 characters.
- **mgmt spec** (`api/openapi.yaml`, then `make api`): every workload
  pattern now matches hostd's rule: `DeploymentCreate.workload`, the
  `workloadName` path parameter, `publicName`, the workload part of
  `volumeID`, and `queueWorkload` (which was
  `^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`). Left as they are: `svc:` names
  (a Tailscale Service), queue names and host IDs (not workloads), and the
  `workload` query filters with no pattern (ListApprovals,
  ListDeployments, ListObjects, ListAudit). The filters only filter, so a
  bad value matches nothing.
- **mgmt handler** (`mgmt/workload_rule.go`): `workloadNameErr` replaces
  `validName` (≤ 63 characters, a leading `-` allowed) on the deploy paths:
  `Deploy`, `deployGroup`, `deployPreview`, `PreflightBundle` (dry run),
  and the derived preview and replica names.
- **FuzzParse**: the check is now "App.Name is tailworks.jsonc's name,
  else (workerd only) the wrangler name, unchanged". The 12-16 nightly's
  input is a seed. Its `SKIP` line in `scripts/fuzz.sh` is gone.

## Tests

- `make lint`: pass.
- `make test`: pass (0 FAIL lines).
- `make test-pg` (local Docker; mbp was asleep): pass.
- `make fuzz FUZZ=FuzzParse FUZZ_TIME=60s`: pass. hostd/bundle FuzzParse
  1,241,795 execs, internal/cron FuzzParse also run; 0 failed, 0 skipped.
- `make changes-check`: ok (protocol, `changes/fix-workload-name-1129.md`).
- `make cli-docs`: no change (no help text changed).
- `make e2e-wrangler`: pass (TestDevWrangler, TestDevViteRedirect).
- Fixtures: none of the 118 tracked wrangler/tailworks configs has a
  name outside the rule. `git grep` of e2e and scripts found no workload
  literal over 41 characters. The compat projects' IDs (their workload
  names) are at most 24 characters.
- New tests: `TestDeployWorkloadNameRule` (mgmt: the spec layer through
  the validating client, and the handler layer with the validator off),
  `TestAppWorkloadNameInvalid` and `TestDeployInvalidWorkloadName`
  (cmd/tw: deploy in an app named `MyWorker` fails with nothing recorded
  in mgmt).

## Findings

- `direct` in `mgmt/api_test.go` says it calls the handler "without the
  spec validator", but since the validator moved into `Server.Handler`
  (validate_requests.go, #970/#1045) it doesn't. The handler-layer test
  uses `Server.specValidationOff` instead (helper `noSpec`). The stale
  comment is left for a separate change.
- Other mgmt checks still use `validName` (≤ 63): d1, logs, public,
  queues (consumer registration), rollback, secrets, servicebind, stores,
  and `promoteRequestFor`. These act on workloads that already exist, so
  the spec patterns already cover what reaches them over the API.
