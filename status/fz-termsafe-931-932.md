# fz-termsafe-931-932: termsafe fast paths check what they return (FZ-11, FZ-12)

Last update: 2026-12-12 PT. `clean`/`cleanUTF8` take `keepTab` and `keepLF`; `Text`'s fast path checks the bytes it returns; the FZ-11/FZ-12 gates in the fuzz harness are gone (issues #931, #932).

## What changed

- `internal/termsafe/termsafe.go`:
  - `clean(s, keepTab, keepLF)` and `cleanUTF8(s, keepTab, keepLF)` share
    one ASCII rule (`cleanByte`): TAB and LF are clean only when allowed;
    other C0 and DEL never are.
  - #932 (FZ-12): `cleanUTF8` used to treat TAB as clean whatever `keepTab`
    said, so `String("ª\t")` returned a raw TAB.
  - #931 (FZ-11): `Text`'s fast path used to check
    `strings.ReplaceAll(s, "\n", "")` and then return `s`. A newline
    splitting a multibyte sequence (`"\xd0\n\x9f"`) looked valid with the
    newline removed, so raw invalid bytes (a lone 0x9b is CSI) went through.
    The fast path is now `clean(s, true, true)` on `s` itself.
- `internal/termsafe/fuzz_termsafe_test.go`: dropped the FZ-11 gate
  (invalid UTF-8 in output) and both FZ-12 gates (raw TAB, CheckName
  branch). These checks now always fail the test, whether or not
  `TW_FUZZ_STRICT` is set.
- `internal/termsafe/termsafe_test.go`: `TestText` covers `"\xd0\n\x9b"`;
  new `TestString` covers `"ª\t"`, `"é\tx"` and others.
- `security/LEDGER.md`: H-termsafe-fastpath and H-termsafe-keeptab now
  **fixed**, with test names.

## Commands run

- `TW_FUZZ_STRICT=1 go test -run '^FuzzString$' -v ./internal/termsafe/`: pass (both committed seeds included).
- `go test ./internal/termsafe/ ./security/attacks/`: pass. `security/attacks` has no termsafe-specific tests today.
- `TW_FUZZ_STRICT=1 go test -run '^$' -fuzz='^FuzzString$' -fuzztime=30s ./internal/termsafe/`: pass (~145k execs).
- `go test -run '^$' -fuzz='^FuzzJSON$' -fuzztime=30s ./internal/termsafe/`: pass (~888k execs).
- `make changes-check`: ok (no upgrade-relevant paths, so no fragment needed).
- `make lint test` after merging origin/master: lint passed; the test run
  failed only on load. About seven other agents' `make lint test` runs were
  sharing this machine, so `cmd/tw`, `mgmt` and `hostd` hit the 20-minute
  package timeout, and some timing-bound tests failed
  (`netd.TestRT3_H09_MaxConnsOneIP`, `mgmtd.TestStartCloseBudget`,
  `hostd.TestR2Streaming`, `hostd.TestWorkerdDeployTimeFailure`,
  `mgmt.TestMigrateStoreCopy`). None of these touch termsafe. The first two
  passed when rerun alone. The termsafe callers' tests pass when run
  directly: `go test -run 'Term|Inject|Safe' ./cmd/tw/`
  (`TestRT3_H13_TerminalInjection`) and
  `go test -run 'TestObjectNameControlsRefused|TestCreateObjectRefusesControlNames' ./mgmt/ ./hostd/`.
  CI's `make lint test` is the full run for this change.
