Last update: 2026-12-12 (PT). Issue #886 (audit security-dataplane SD-04): tw-hostd refuses an upgrade order for an older release unless mgmt marks it as a downgrade; `tw upgrade fleet --downgrade` is the explicit fleet rollback. Gates below.

# fix-hostd-downgrade-886

Branch `fix-hostd-downgrade-886`, off master at ef42c47e (#1030). Closes
#886, option (a) of the maintainer's decision (2026-12-13).

## What was wrong

`hostd/upgrade.go` verified a pushed release's signature and that its
`VERSION` was the one ordered, but not that the order moved the host
forward. mgmt's plan skipped hosts at or past the target and `tw upgrade`
refused a non-newer release, so the host relied on mgmt (threat model B10):
a wrong or compromised tw-mgmt could order a signed older release with a
known bug and the host would install it.

## Change

- `hostd/upgrade_downgrade.go` (new): `downgradeRefusal(running, order)`
  and `ErrDowngradeRefused = "downgrade_refused"`. `hostd/upgrade.go`:
  `UpgradeOrder.Downgrade` (`downgrade`, omitempty) and one call in
  `upgradeHandler` after the order's shape check: a refused order is a
  `409 downgrade_refused` (`hostd/http.go` `errStatus`, one line), logged
  as a warning, and nothing starts. The guard compares against
  `h.version()`, the version the host reports to mgmt.
- **Version rule** (`internal/version`, the same comparison mgmt's
  `atLeast` and `tw upgrade` use): `MAJOR.MINOR.PATCH`, suffix ignored
  (`0.7.1-1a2b3c4d-dirty`, `0.7.1-dev`, `v0.7.1` all compare as 0.7.1).
  Refused: ordered < running and the order isn't marked. Allowed: ordered
  ≥ running (equal is not a downgrade), or marked. **A running version that
  doesn't parse (`dev`, the default of `go build` and `go test`, or
  nothing) never refuses**: there is nothing to compare, and a developer
  build is never refused, as in the skew checks (ADR-041 §7). The ordered
  version always parses (`artifactNameRE`).
- `mgmt/upgrades_downgrade.go` (new): `hostAtTarget` (at least the target
  for an upgrade; exactly the target for a downgrade run),
  `skippedHostDetail` (a newer host's skip now says `tw upgrade fleet X
  --downgrade would install it`), `downgradeNote`, `pushError` +
  `newPushError` (a non-2xx push keeps the host's `code` and `message`,
  the message clipped to 300 printable runes), `downgradeRefused(err)`.
- `mgmt/upgrades.go`: `Downgrade bool` on `UpgradeRequest`, `UpgradePlan`
  and `UpgradeRun` (own comment groups); the plan uses `hostAtTarget`
  and marks `p.Downgrade`; `StartUpgrade` copies it to the run and the
  `upgrade_start` audit record gets `downgrade: true` when set;
  `advanceHost` uses `hostAtTarget` in the `""` and `wait` phases, adds
  `"downgrade": true` to the push body only for a downgrade run, and on
  `downgrade_refused` writes a `deny` audit record (code, run, host,
  target, the host's version) and pauses the run at once with
  `host <id> refused the upgrade order: <the host's error>` instead of
  retrying until `--settle`. Other push errors keep the retry behaviour.
- `mgmt/placement_service.go`: `pushJSON`'s non-2xx branch returns
  `newPushError(path, resp)` (two lines; the error text starts with the
  same `push <path>: <status>` as before).
- `api/openapi.yaml`: `UpgradeRequest.downgrade`, `UpgradePlan.downgrade`,
  `UpgradeRun.downgrade` (optional booleans) and a sentence on
  `CreateUpgrade`. `make api` regenerated `mgmt/api/v1/api.gen.go` and
  `docs/contracts/mgmt-api.md`; `hostd/mgmtapi/v1/client.gen.go` is
  unchanged (no listed operation changed, so `include-operation-ids`
  needed nothing). The push body (`POST /v1/push/upgrade`) is not in the
  spec; the field is documented on `hostd.UpgradeOrder` and in ADR-041 §8.
- `cmd/tw/upgrade_downgrade.go` (new): `downgradeFlag` (`--downgrade`),
  `fleetRunKind`, `fleetPlanTitle`. `cmd/tw/upgrade_fleet.go`: the flag
  on `upgradeFleetOpts` (so `tw upgrade --downgrade` on a linked machine
  works too, and a local `tw upgrade --downgrade` is refused as a
  fleet-only flag, as the other fleet flags are), one item per line in
  `names`, `request()` copies it. `cmd/tw/upgrade.go`: the usage line,
  the confirmation says "downgrade run", the plan's title says
  `Downgrade to tailworks X`. `make cli-docs` → `docs/cli.md`.
- Docs: `docs/errors.md` `### downgrade_refused` (When/Fix),
  `docs/upgrading.md` "Roll a fleet back" (new subsection) and a sentence
  where the host's signature check is described, ADR-041 §8 "Hosts"
  bullet. `changes/fix-hostd-downgrade-886.md` (`kind: security`,
  `upgrade: [protocol]`, operator note). `security/LEDGER.md` row
  `H-hostd-downgrade-order` → **fixed** in place.

## Decisions (for the lead)

- **Refuse strictly older, not `≤`.** The issue's "What to change" said
  `≤`; the decision comment and the brief say "lower". Reinstalling the
  running version isn't a downgrade, and mgmt's plan never orders it; a
  same-version order from a compromised mgmt restarts the host, which the
  control plane can do in other ways anyway.
- **The mark is per run, on the wire per order.** `UpgradeRequest.downgrade`
  → `UpgradeRun.Downgrade` → every push order of that run carries
  `downgrade: true`. A run without the flag never sends the key (the
  test checks the body), and never plans a step for a newer host, as
  before.
- **mgmt is never downgraded by a run.** The existing blocker (`to` older
  than this tw-mgmt) stands with the flag too. A fleet rollback is
  `tw upgrade rollback` on mgmt's machine (or the deployment system),
  then `tw upgrade fleet <that version> --downgrade` for the hosts. This
  is the first time a fleet run can move hosts back at all: before, a
  newer host was always skipped, so `tw upgrade rollback`'s hint "a fleet
  goes back with another upgrade run" didn't work for hosts.
- **Only `downgrade_refused` pauses the run at once.** Other 4xx answers
  from the host (`bad_request` for a host that no longer self-upgrades,
  `push_unauthorized`) keep today's retry-until-settle behaviour; treating
  every 4xx as final would be a behaviour change outside this issue
  (noted below as a follow-up).
- **Host text is sanitised at mgmt.** The host's refusal message ends up
  in `run.reason`, the step detail and the audit trail: `newPushError`
  clips it and replaces unprintable runes (the test sends `\x1b[2J`).
  `printRun` still prints the reason raw, as it did for host versions;
  the stored record is clean.

## Gates (2026-12-12, this worktree, macOS arm64, Go 1.27.5, workerd 2026-12-08 after `make deps`)

| Command | Result |
| --- | --- |
| `make lint` | exit 0. Tail: `check-secrets-test: ok (11 fixtures)` / `check-secrets: ok`; `govulncheck`: `No vulnerabilities found.` (the first run failed `api-check` only because the regenerated files weren't committed yet; passed once they were) |
| `make test-docs` | `ok github.com/rosskukulinski/tailworks/docs 0.417s`, `ok .../internal/catalog 0.133s`, `ok .../internal/compatdoc 2.798s`, `ok .../cmd/tw 0.680s` (CLIReference, DocRefCheck, …) |
| `go test -count=1 -run 'TestSelfUpgradeRefusesDowngrade' ./hostd/` | `ok github.com/rosskukulinski/tailworks/hostd 0.428s` |
| `go test -count=1 -v -run 'TestUpgradeRunDowngradeFlag\|TestPushErrorReadsHostBody' ./mgmt/` | `--- PASS: TestPushErrorReadsHostBody (0.00s)` / `--- PASS: TestUpgradeRunDowngradeFlag (0.36s)` / `ok github.com/rosskukulinski/tailworks/mgmt 0.649s` |
| `go test -count=1 -run 'TestUpgradeFleetDowngradeFlag\|TestUpgradeWantVersionKeepsPrerelease\|TestDocRefCheckErrorCodes' ./cmd/tw/` | `ok github.com/rosskukulinski/tailworks/cmd/tw 0.475s` |
| `go test -count=1 -timeout 30m ./hostd/ ./mgmt/ ./cmd/tw/` | first run, before `make deps`: `ok .../mgmt 23.249s`; `hostd` and `cmd/tw` FAIL with ~98 `Could not resolve "@tailworks/tailnet"` (the JS packages weren't built in this fresh worktree; not related). After `make deps`: `ok github.com/rosskukulinski/tailworks/cmd/tw 92.926s`; `FAIL github.com/rosskukulinski/tailworks/hostd 233.824s` with one failure, `--- FAIL: TestLockTemplate/ClientWithLockRenewsAndFences (4.33s)` `lockuser /with: 299 … lease_expired … lease deadline passed without a successful renewal`, the known load flake (#196, closed). Alone: `go test -count=1 -run 'TestLockTemplate' ./hostd/` → `ok github.com/rosskukulinski/tailworks/hostd 26.085s`. Nothing in this branch touches locks. |
| `make e2e-upgrade` | `upgrade-from: v0.8.0, the newest published release, is this tree's version: upgrading from this tree (self)`; `--- PASS: TestUpgradePreviousToCandidate (45.30s)` / `PASS` / `ok github.com/rosskukulinski/tailworks/e2e/upgrade 47.162s`; exit 0 |
| `make e2e-tw-upgrade` | `join_test.go:171: ✓ fleet upgrade run up_9af9c20a4f11eb7a to 0.8.1 done in 18s` / `--- PASS: TestJoinedHostFleetUpgrade (72.19s)` (a joined host stamped 0.8.0 takes the pushed 0.8.1 through the new guard: an upgrade, no mark needed) / `--- PASS: TestTwUpgradeSingleMachine (113.18s)` / `--- PASS: TestUpDownBudget (11.10s)` / `PASS` / `ok github.com/rosskukulinski/tailworks/e2e/twupgrade 196.736s`; exit 0 |
| `make test-pg` | not run: no store method or migration changed |

### After merging `origin/master` (7069d53e, before the PR; #1052, #1056–#1059 had landed)

The merge was clean (`api/openapi.yaml`, `docs/errors.md` and the two
generated files auto-merged); `make api` and `make cli-docs` on the merged
tree changed nothing, so the generated files match the merged spec.

| Command | Result |
| --- | --- |
| `make lint` | exit 0; `check-secrets-test: ok (11 fixtures)` / `check-secrets: ok`; `No vulnerabilities found.` |
| `go test -count=1 -timeout 30m ./hostd/ ./mgmt/ ./cmd/tw/` | `ok github.com/rosskukulinski/tailworks/hostd 366.500s` / `ok github.com/rosskukulinski/tailworks/mgmt 36.778s` / `ok github.com/rosskukulinski/tailworks/cmd/tw 176.444s`; exit 0 (the lock flake didn't recur) |
| `make e2e-upgrade`, `make e2e-tw-upgrade` | not rerun after the merge: the merged commits (kv journal, gzipped bundles, Node cron, guest image donor, repo docs) touch no upgrade, push or release path |

## Not done / follow-ups

- Generalising "a host's 4xx is final" to every push refusal (a host
  restarted without `-self-upgrade` would pause the run at once instead of
  after `--settle`). Not filed.
- `cmd/tw` `printRun`/`printFleetPlan` print run reasons and step details
  raw (pre-existing; the audit's SD-05 covered other commands). mgmt now
  stores a printable reason, so nothing new reaches the terminal unclean.
- `make test-pg` not run: no store method or migration changed.
