Last update: 2026-12-12 PT. Obs series key made injective (#1011).

## What changed

- `internal/obs/serieskey.go`: `seriesKey` length-prefixes each label value
  (`<len>:<value>`), so the series key is injective. Before, `seriesLocked`
  joined labels with NUL, and a label value containing NUL (a tail event's
  `event` or `outcome`) could fold two distinct label sets into one series.
  A key always starts with a digit, so it can't equal the overflow key.
- `internal/obs/metrics.go`: `seriesLocked` calls `seriesKey` (one line).
- `internal/obs/serieskey_test.go`: `TestSeriesKeyNULCollision` (the two
  label sets from the issue stay two series; fails on the old code) and
  `TestSeriesKeyInjective`.

## Not done here

- `FuzzTailBody` (`hostd/fuzz_tail_test.go`) is not on master or any pushed
  branch yet (it belongs to #944, branch `fuzz-host-channels`), so its `miss`
  gate can't be dropped in this branch. Commented on #944 so the harness lands
  without the gate for the NUL seed.

## Tests

- `go test -count=1 ./internal/obs/`: ok. `TestSeriesKeyNULCollision` fails
  against master's `metrics.go` (checked by swapping the file in).
- `go test -count=1 -run 'Telemetry|Metrics|Tail' ./hostd/`: ok.
- `go vet ./internal/obs/`, `GOOS=linux go vet ./internal/obs/`: ok.
- `bin/lint/staticcheck ./internal/obs/` (darwin and linux): ok. gofmt clean.
  `sh scripts/check-changes.sh`: ok (no upgrade-relevant paths).
- `make lint test`: could not complete locally. The machine's disk was full
  (`no space left on device` from the Go build cache, about 150 MB free and
  shared with other agents), which also produced a spurious staticcheck
  U1000 in `hostd/vm/agent.go` (master CI is green on it). Relying on CI.
- `make e2e-observability`: skipped, build fails with `no space left on
  device` on this machine.
