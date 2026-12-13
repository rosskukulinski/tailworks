Last update: 2026-12-12 18:20 PT. FZ-03 (#923) and FZ-04 (#924) fixed in internal/releasesig; fuzz gates removed.

# fz-releasesig-923-924

Two findings from the December 2026 audit's fuzzing workstream, both in
`internal/releasesig`.

## What changed

- **#923 (FZ-03): `Verify` refuses trailing data in the SSHSIG body.**
  The wire reader has a `rest()` method. After `sigBlob` is read, any
  bytes left over are an error (`SSH signature: N trailing bytes`). The
  FZ-03 gate in `FuzzVerifyMutated` is gone, so a signature with a
  trailing byte now always fails the harness, not only under
  `TW_FUZZ_STRICT`.
- **#924 (FZ-04): `ExtractTarGz` removes the partial tree when it refuses
  an archive.** If extraction fails after `ExtractTarGz` has created
  `dir`, it runs `os.RemoveAll(dir)`. The doc comment says so. If `dir`
  already existed, it is left for the caller, so the extractor never
  deletes a directory it didn't create. Both callers (`cmd/tw/upgrade.go`
  `extractRelease` and `hostd/upgrade.go` `selfUpgrade`) pass a fresh
  `.../x` directory, so in practice the tree is always removed. The FZ-04
  gate in `FuzzExtractTarGz` is gone: a symlink that resolves outside the
  target now always fails. A new oracle also fails when `ExtractTarGz`
  returns an error but leaves `dir` behind.

## Commands run

- `TW_FUZZ_STRICT=1 go test -run '^FuzzVerifyMutated$' ./internal/releasesig/`: ok
- `TW_FUZZ_STRICT=1 go test -run '^FuzzExtractTarGz$' ./internal/releasesig/`: ok
- The same two seed runs against origin/master's `extract.go` and
  `releasesig.go`, with the new harness: FAIL, as expected (the harness
  catches the old behaviour).
- `TW_FUZZ_STRICT=1 go test -fuzz=<T> -fuzztime=30s ./internal/releasesig/`
  for `FuzzVerify`, `FuzzVerifyMutated` and `FuzzExtractTarGz`: PASS, no
  new crashers.
- `make lint`: ok (all steps, including govulncheck and the e2e vet tags).
- `make test` (after merging origin/master): the run hit load-related
  timeouts in packages this change doesn't touch: `mgmt` and `cmd/tw`
  (20m test timeouts), `internal/mgmtd` `TestStartCloseBudget` (2.11s
  against a 2s budget), and R2/KV client timeouts. The machine's load
  average was about 190 from other parallel runs. Rerun on their own:
  `go test -count=1 ./internal/releasesig/ ./hostd/ ./internal/mgmtd/`
  ok; `go test -count=1 -run 'Upgrade|Release|Extract' ./cmd/tw/` ok.
  CI runs the full `make lint test`.
- `make changes-check`: ok (no upgrade-relevant paths changed, no
  release-note fragment needed).
- `make e2e-upgrade`: the first run failed under the same load, with mgmt's
  socket refusing connections at upgrade_test.go:325 while the previous
  mgmt restarted. That path doesn't extract or verify a release. The rerun
  passed (`TestUpgradePreviousToCandidate` PASS, 35.8s).
- `make e2e-tw-upgrade`: PASS (`TestTwUpgradeSingleMachine`,
  `TestJoinedHostFleetUpgrade`, `TestUpDownBudget`).
