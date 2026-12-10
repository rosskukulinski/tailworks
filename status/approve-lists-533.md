Last update: 2026-12-09 PT. Issue #533: `tw approve` lists with no instance; `tw approvals` is a hidden list-only alias.

## What changed

- `tw approve` with no instance (`tw approve`, `tw approve <workload>`)
  lists what waits; `--decided` adds decided and timed-out approvals.
  `tw approve <workload> <instance> [...]` decides, as before.
- `tw approvals [workload] [--all]` stays as a hidden alias that only
  lists. A second positional is `bad_request`, so a read-named command
  never decides.
- `bad_request` guards on `tw approve`: `--reject`, `--comment`,
  `--workflow`, `--step` without `<workload> <instance>`; `--decided`
  with an instance; more than two positionals.
- Schema: `$defs/approvals` renamed to `$defs/approve.list`
  (`cmd/tw/cli_json_test.go` covers `tw approve` and `tw approvals`);
  `docs/cli-json.md` notes the two shapes.
- Text that taught `tw approvals` now says `tw approve`: the withFix
  strings in `cmd/tw/approve.go`, `cmd/tw/notify.go`, the admin UI's
  approvals page, `api/openapi.yaml` (+ `make api`),
  `mgmt/whoami_tenants.go`, docs/approvals.md, docs/errors.md,
  docs/COMPAT.md, docs/contracts/hostd-api.md, the refund-approval
  template README, `js/packages/tailnet/src/workflows.ts`, and dated
  notes in ADR-040 and ADR-047. `make cli-docs` rerun.
- `TestApproveCLI`: lists with zero and one positional (and the alias),
  refuses the alias with two positionals, decide flags without an
  instance and `--decided` with one, and checks none of these reached
  the host.

## Tests

- `go test ./cmd/tw -count=1`: ok.
- `make lint`: ok (after merging `origin/master`).
- `make templates-typecheck`: ok.
- `make test` (on mbp via mbp-test.sh): every package ok except
  `cmd/tw:TestCLISingleProcess`, which failed its 1s `tw kill` bound
  (1.67s, loaded runner; unrelated). Rerun alone: ok.
