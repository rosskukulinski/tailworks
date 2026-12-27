Last update: 2026-12-26 PT. CI reports Go test coverage, without a threshold (issue #1186).

## What's built

- `make test GO_COVER=<file>` (or `test-go`) adds `-covermode=atomic
  -coverprofile=<file>` to `test-go`'s first `go test` line. Unset, the
  command is the same as before.
- `scripts/cover-summary.sh <profile> [base]`: a Markdown table of the total,
  the Go files the branch changes, and each package, without `*.gen.go`. A
  block listed twice counts once, so the profiles of a split `test` job can
  be concatenated.
- `ci.yml`, job `test`: the table goes to the job log (so `gh run view --log`
  has it; job summaries have no API) and the job summary, the profile to the
  `go-coverage` artifact (7 days). Both steps are `continue-on-error`, and a
  docs-only PR skips them.
- `scripts/cover-summary-test.sh`, run by `make lint`.

## Tests

- `make lint`: pass.
- `make test GO_COVER=/tmp/cover.out` (macOS arm64, `-race`): pass, 69.7 % of
  62,029 statements, the same as the issue's baseline.
- `go tool cover -func` reads the profile (55.2 % with generated code).


## Cost on CI

Runner CPUs make `make test` vary about 2x (631 to 1275 s in 24 `master`
runs), so a few PR runs can't show a 10 % change. A temporary workflow (run
52076214164, removed again) timed both variants on each of 6 runners, half
with coverage first. The second run on a runner is about 13 % faster
whichever it is. With that cancelled out, coverage costs -1 % on the longest
package (`mgmt`, all 6 pairs) and +0.3 % on `make test` (the 2 pairs where
both passed). In the other 4 pairs the run without coverage hit a failing
test: `TestCLIOAuth` twice, `TestPublicIngress`,
`TestFenceResetsCallerAfterLostRST` (also red on `master` at 6e3d8f9c), and in
the last one `TestExperimentalMatchesUpstream` too.
