# fz-canonicalpath-928: CanonicalPath refuses `//` (FZ-08)

Last update: 2026-12-12 PT. `publicspec.CanonicalPath` refuses any path containing `//`; the FZ-08 gate in the fuzz harness is gone (issue #928).

## What changed

- `internal/publicspec/publicspec.go`: `CanonicalPath` refuses a path that
  contains `//` before the trailing-slash trim. The trim turned `//` into
  `/`, so `//` passed the `path.Clean` check and reached the app as `//`.
- `internal/publicspec/publicspec_test.go`: `TestCanonicalPath` refuses
  `//`, `///`, `/a//` and `//a`, given as a decoded `url.URL.Path` (since
  `url.Parse` reads a leading `//` as an authority).
- `internal/publicspec/fuzz_canonicalpath_test.go`: dropped the FZ-08
  `TW_FUZZ_STRICT` gate; the general doubled-slash check now covers `//`.

## Commands run

- `TW_FUZZ_STRICT=1 go test -run '^FuzzCanonicalPath$' ./internal/publicspec/`: pass.
- `go test ./internal/publicspec/`: pass.
- `go test -run '^$' -fuzz=FuzzCanonicalPath -fuzztime=30s ./internal/publicspec/`: pass (~11.7M execs).
- `make lint test` after merging origin/master: lint passes; `test` had three
  timing failures in unrelated packages while several other worktrees ran
  `make lint test` on the same machine (`TestStartCloseBudget` in
  `internal/mgmtd`, `TestWarmKeyRefillRespectsThrottle` in `mgmt`,
  `TestR2Streaming` and a 20m timeout in `hostd`). Each passes alone:
  `go test -count=1 -run <name> <pkg>`: all ok.
- `make changes-check`: ok (no upgrade-relevant paths changed).

## Skipped

- `make e2e-public`: needs a real tailnet with Funnel and credentials.
