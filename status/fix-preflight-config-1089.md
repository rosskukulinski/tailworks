Last update: 2026-12-13 10:02 PT. The deploy and its dry run apply one rule to a bundle's tailworks.jsonc: absent is fine when the request names its namespaces, unreadable is 400 bad_bundle either way (issue #1089).

# fix-preflight-config-1089

Issue #1089 (bug, audit-2026-12, architecture workstream; found while
fixing #1062 in PR #1084): `PreflightBundle` (the deploy dry run,
`POST /v1/deployments?dryRun=true`) acted on a `BundleConfig` error only
when the request named no `namespaces` (`if err != nil && len(classes) == 0`).
So a bundle whose `tailworks.jsonc` can't be read got 200 from the dry run,
while the deploy refused it. The tolerance is there for one case: a request
that names its namespaces may leave `tailworks.jsonc` out, and
`BundleConfig` reported that with the same kind of error as a file it can't
parse.

## Reproduction (before the fix)

The same bundle (`wrangler.jsonc`, `index.js` and the `tailworks.jsonc`
below), with and without `namespaces` (`[{"class":"A","tags":["tag:ttest"]}]`),
sent to the dry run and the deploy in mgmt's API test env:

| tailworks.jsonc | namespaces | dry run | deploy |
|---|---|---|---|
| empty file | yes | 200 | 400 bad_bundle |
| syntax error | yes | 200 | 400 bad_bundle |
| `{"replicas": "two", ...}` (a field only mgmt reads, mistyped) | yes | 200 | **202**: deployed without the whole file |
| any of the three | no | 400 bad_bundle | 400 bad_bundle |

The deploy's own `BundleConfig` call (`mgmt/service.go`) had the same
tolerance. A syntax error was still refused there, by `BundleContainers`,
but a file that is valid JSONC and only fails to unmarshal into `TwConfig`
went through, and mgmt ignored its Service, public routes, replicas,
placement and spawn limits. `TestAPIDeployRefusesUnboundedJSONC` (#1084)
documented the dry run skipping a tailworks.jsonc past hostd's bounds and
only checked it didn't answer 5xx.

## What changed

- `mgmt/bundle.go`: `BundleConfig` returns the sentinel `errNoTwConfig`
  (same message, "bundle has no tailworks.jsonc") for a bundle with no root
  `tailworks.jsonc`. `configRefusal(err, namespaces)` is the one rule: go on
  when `err` is nil, or is `errNoTwConfig` and the request names its
  namespaces; any other error is `400 bad_bundle` with `BundleConfig`'s
  message, which names the file.
- `mgmt/service_v1.go` (`PreflightBundle`) and `mgmt/service.go` (`Deploy`):
  the refusal condition is a `configRefusal` call, one changed `if` each.
- `mgmt/bundle_config_test.go` (new): `TestBundleConfigNoFile` pins the
  sentinel (absent at the root, or only under `app/`, is `errNoTwConfig`; an
  empty file, a syntax error, a mistyped field and an escaping tar path are
  other errors). `TestDeployAndDryRunAgreeOnTwConfig` sends each unreadable
  `tailworks.jsonc` to the dry run and the deploy, with and without
  namespaces, and requires `400 bad_bundle` with exactly `ParseTwConfig`'s
  message from both and no assignment; then a bundle without
  `tailworks.jsonc` passes both with namespaces (the deploy lands on h1) and
  is refused by both without.
- `mgmt/bundle_jsonc_test.go`: `TestAPIDeployRefusesUnboundedJSONC` now
  requires `400 bad_bundle` naming the file and bound from the dry run with
  namespaces too (was: not 5xx), and its comment says why.
- `changes/fix-preflight-config-1089.md`: `kind: fix`, `upgrade: []`.
  `make changes-check` didn't ask for one (no upgrade-relevant path); it is
  there because direct API clients see the deploy refuse what it used to
  accept.

## Left alone

- The other `BundleConfig` callers read the config only when it parses and
  refuse nothing: `namespacesIfNoConfig` and `dryPlace` (hostops.go),
  forgetpolicy.go, the caller grant in policyapply.go, and `deployGroup`
  (workload_replicas.go). `deployGroup` passes the request's own namespaces
  to the inner `Deploy` (`rr := r`), which applies the rule, so a replica
  group can't get around it.
- `tw` never sends `namespaces` (it posts only tenantID, workload and
  bundle), so `tw deploy`, `tw policy` and their dry runs are unchanged.
- A deployment stored before this fix with a mistyped mgmt-only field and
  explicit namespaces (only a direct API client could make one; the deploy
  answered 202) is refused with `400 bad_bundle` when a drain, DO failover
  or rollback redeploys it through `Deploy`. Not handled: it is the rule the
  issue asks for, and the refusal names the field.

## Tests

Final run: this branch merged with `origin/master` at 795c4fa4 (merge
commit 88f34f56). `make lint` and `make test` also passed on the earlier
merge with 644eda5e.

- Before the fix: `go test -count=1 ./mgmt/ -run TestDeployAndDryRunAgreeOnTwConfig`
  failed (`POST /v1/deployments?dryRun=true: got 200, want 400 bad_bundle`).
  With only the `PreflightBundle` change, it failed on the deploy
  (`POST /v1/deployments: got 202, want 400 bad_bundle`, the mistyped
  field); both changes are needed.
- `go test -count=1 ./mgmt/ -run 'TestBundleConfigNoFile|TestDeployAndDryRunAgreeOnTwConfig|TestAPIDeployRefusesUnboundedJSONC|TestBundleReadersBoundJSONC|TestBundleFiles|TestAPIDeployRefuses|FuzzBundleReaders|FuzzBundleTar'`:
  ok (all 10 pass).
- `make lint`: exit 0 (`check-changes: ok (no upgrade-relevant paths
  changed)`, staticcheck, govulncheck, `check-secrets: ok`).
- `make test`: exit 0. 76 Go packages ok, 0 FAIL (`mgmt` 268s, `hostd`
  347s, `cmd/tw` 201s under `-race`; `TestPanicIsolation` ok); JS suites
  7/7, 11/11, 76/76, 16/16 and 3/3 pass.
- Extra suites from AGENTS.md: none apply (no store, migration, lease,
  mint, reaper, audit, placement, queue or upgrade-relevant change).
