Last update: 2026-12-21. Fixed the nodecert fuzz harness's lim oracle (#1153).

# tackle-agent-ready-issues: nightly fuzz crash in FuzzSignVerify (#1153)

## Finding

The nightly fuzz run on 2026-12-20 (792e4fb5) failed `internal/nodecert
FuzzSignVerify` with `lim` = `1E700`. It was a harness bug, not a product
bug. `1E700` is valid JSON, so Sign accepts it and Decode returns the same
bytes. But `samePayload` compared `lim` by unmarshalling into `any`, which
fails on a number beyond float64, so the comparison returned false.

The product handles it: `caps.Intersect`, the only consumer that interprets
`lim`, decodes with `UseNumber`, and refuses (narrows to nothing) any
`lim` it can't parse.

## Change

- `internal/nodecert/fuzz_nodecert_test.go`: `samePayload` decodes `lim`
  with `UseNumber`, the same way caps does.
- `internal/nodecert/testdata/fuzz/FuzzSignVerify/e8953bc4d3221e24`:
  the crashing input, rebuilt from the run's log, as a regression seed.
- `security/audit-2026-12/fuzzing.md` §3 "Harness mistakes": the
  `UseNumber` rule was already there, and this notes that it recurred.
- Checked the other fuzz harnesses for the same mistake. The other
  `json.Unmarshal` calls are typed decodes, or differentials whose two
  sides decode the same way, so none of them is an `any` equality oracle.

## Tests

- `TW_FUZZ_STRICT=1 go test -run '^FuzzSignVerify/e8953bc4d3221e24$' ./internal/nodecert/`:
  failed before the fix, passes after.
- `make fuzz FUZZ=FuzzSignVerify FUZZ_TIME=60s`: pass (63 s, 4,336,468 execs).
- `make changes-check`: ok (no upgrade-relevant paths).
- `make lint test`: pass.
