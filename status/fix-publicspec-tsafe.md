# fix-publicspec-tsafe: control bytes in public route patterns; tsafe for tw public/expose/images/approvers/telemetry (#887)

Last update: 2026-12-12 PT. `publicspec.validPattern` refuses control bytes, and the CLI outputs the dataplane audit's SD-05 named print through `tsafe` (issue #887, ledger `H-i5-public-routes`, invariant I5).

## What changed

- `internal/publicspec/publicspec.go`: `validPattern` refuses a byte below
  0x20 or 0x7f (`hasControl`, the check `CanonicalPath` already used) before
  its other checks. The package is shared, so `tw deploy`'s preflight,
  tw-mgmt's deploy gate and tw-hostd's bundle parser all refuse the route.
  Before, `path.Clean` kept `\x1b` and a pattern like `"/a\x1b[2J"` was
  accepted and printed raw by `tw deploy`.
- `cmd/tw/public.go`: `printPublic` prints `tsafe(URL)` and
  `tsafeAll(routes)`; `doctorPublic`'s `public_probe` details use
  `tsafe(URL)`.
- `cmd/tw/app.go`: the two `--wait-public` lines print `tsafe(p.URL)`.
- `cmd/tw/exposenames.go`: the `tw expose names` table prints the name and
  `claimedBy` through `tsafe`.
- `cmd/tw/images.go`: `tw image public add` and `ls` print every field
  through `tsafe`.
- `cmd/tw/approvers.go`: `tw policy`'s approvers note prints the preflight's
  `unapprovedWorkflows` through `tsafe`.
- `cmd/tw/telemetry.go`: `tw telemetry show|set` print the endpoint, signals,
  header names and the endpoint's host through `tsafe`.
- Tests, written first and failing on master:
  `publicspec.TestValidatePatterns` refuses `"/a\x1b[2J"`, `"/a\r\nb"`,
  `"/a\x00"`, `"/a\x7f"`, `"/a\x1f"` and `"/a\x1b[2J/*"`;
  `cmd/tw.TestRT_I5_PublicOutputTerminalInjection` drives `tw expose names`,
  `tw image public ls`, `tw image public add` and `tw telemetry show` against
  a fake mgmt that returns the H13 hostile string (human and `--json`, which
  must decode back to the exact string), and calls `printPublic` (its three
  states) and `printApproverGrants` directly.
- `security/LEDGER.md`: `H-i5-public-routes` marked fixed, in place.
- `changes/fix-publicspec-tsafe.md`: release-note fragment (`kind: security`).

No help text changed, so `docs/cli.md` is unchanged.

#928 (FZ-08, `CanonicalPath` and `//`) was in the original brief but had
already landed on master (PR #965, branch `fz-canonicalpath-928`), so nothing
of it is in this branch; its ledger row was left alone.

## Commands run

- `go test -count=1 -run '^TestValidatePatterns$' ./internal/publicspec/`
  before the fix: FAIL (the six control-byte patterns accepted).
- `go test -count=1 -run '^TestRT_I5_PublicOutputTerminalInjection$' ./cmd/tw/`
  before the fix: FAIL (`tw expose names: raw control byte 0x1b at 60`).
- `go test -count=1 ./internal/publicspec/... ./internal/termsafe/...`: ok.
- `TW_FUZZ_STRICT=1 go test -count=1 -run '^FuzzCanonicalPath$' ./internal/publicspec/`:
  ok (the committed seeds `//` and `A:` in place).
- `go test -count=1 -timeout 9m ./cmd/tw/...`: ok (26.8 s; includes
  `TestCLIReferenceUpToDate`).
- `make lint`: ok (api-check, compat-check, changes-check, gofmt, vet,
  staticcheck, vulncheck, check-secrets).

## Skipped

- The full `make test`: other suites were running on this machine; CI runs
  it on the PR.
- `make e2e-public`: needs a real tailnet with Funnel.
