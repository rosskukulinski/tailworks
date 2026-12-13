# fz-assetrules-926: asset rules refuse control bytes and invalid UTF-8 (FZ-06)

Last update: 2026-12-12 PT. `ParseRedirects` / `ParseHeaders` refuse control bytes and invalid UTF-8; fuzz harness checks are fatal and ungated (issue #926).

## What changed

- `hostd/bundle/assetrules.go`: new `checkField` refuses a field holding a
  byte below 0x20, 0x7f, or invalid UTF-8. `ParseRedirects` checks every
  whitespace-split field (from, to, status); `ParseHeaders` checks each path
  line and each header value (names already pass `headerNameRE`). Errors
  carry the `_redirects:<n>:` / `_headers:<n>:` line.
- `hostd/bundle/fuzz_assetrules_test.go`: `logControl` is now `checkControl`
  and fatal; the invalid-UTF-8 and embedded-CR checks are fatal without the
  `TW_FUZZ_STRICT` gate; header paths and values are checked too; a header
  name with whitespace is fatal.
- `hostd/bundle/assetrules_test.go`: invalid-input cases for the saved fuzz
  inputs (`/\x80 /`, `/\xc4`, `/\n 0:0\r0`, `/x\x00 /y`) and others, checking
  the line-numbered error text.
- `changes/fz-assetrules-926.md`: release-note fragment (fix).

## Commands run

- `TW_FUZZ_STRICT=1 go test -run '^FuzzParse(Redirects|Headers)$' ./hostd/bundle/`: pass (and without the env var: pass).
- `go test ./hostd/bundle/`: pass.
- `go test -run '^$' -fuzz='^FuzzParseRedirects$' -fuzztime=30s ./hostd/bundle/`: pass (~75k execs).
- `go test -run '^$' -fuzz='^FuzzParseHeaders$' -fuzztime=30s ./hostd/bundle/`: pass (~89k execs).
- `make lint test` after merging origin/master: lint passed. `test` failed
  only on wall-clock tests while the machine's load average was ~150 (other
  agents): `TestParseWorstCaseIsCheap` (internal/cron), `TestStartCloseBudget`
  (internal/mgmtd), `TestWarmKey*` / `TestUpgradeRun` (mgmt),
  `TestRedeployAfterLeaseExpired` / `TestEntryNodeStableName` /
  `TestR2Streaming` (hostd), `TestGeneratedCronCancelledOnDisconnect` /
  `TestCtxAbortRecreates` (hostd/gen). None touch asset rules; each passes
  rerun alone with `go test -count=1 -run '<names>' <pkg>`.

## Skipped

- `make e2e-compat` (assets): needs the real tailnet-1 credentials and a
  real tw-hostd host; not run here. The parser change only refuses inputs
  that previously failed at request time; the unit and fuzz tests cover it.
