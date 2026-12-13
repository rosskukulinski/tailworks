# fix-r2wire-fold-refs-1000

Issue #1000: `r2wire.Fold` and `r2wire.Refs` decoded different structs, so an
index entry with a wrong-typed field was an error for only one of the two
readers (the object listing or the fs sweep), and `ErrNewer` was decided
separately.

## Change

- `internal/r2wire/entry.go`: one `entry` struct with the union of both
  readers' fields, and `decodeEntry`, which decodes it and decides `ErrNewer`
  (newer `v`, unknown op) once. `Fold.Add` and `Refs.Add` both call it.
- `internal/r2wire/fuzz_refs_test.go`: `FuzzAdd`'s two agreement checks are
  now `t.Fatalf`.
- `internal/r2wire/entry_test.go`: `TestReadersAgree` feeds the issue's four
  entries (and a few control entries) to both readers.

## Tests

- `TW_FUZZ_STRICT=1 go test -run '^FuzzAdd$' ./internal/r2wire/`: pass
  (including the three saved inputs).
- `TW_FUZZ_STRICT=1 go test -count=1 ./internal/r2wire/`: pass.
- `TW_FUZZ_STRICT=1 go test -run '^$' -fuzz='^FuzzAdd$' -fuzztime=30s ./internal/r2wire/`: pass (~2.9M execs).
- `TW_FUZZ_STRICT=1 go test -run '^$' -fuzz='^FuzzJournal$' -fuzztime=30s ./internal/r2wire/`: pass.
- `gofmt -l`, `go vet ./internal/r2wire/ ./mgmt/`, and
  `staticcheck -matrix ./internal/r2wire/` (linux and darwin): clean.
- `make changes-check`: ok (no upgrade-relevant paths changed).
- `make lint test`: could not complete locally. The shared machine's disk was
  full (about 135 MiB free), so staticcheck and the mgmt test link failed with
  "no space left on device" in packages this branch doesn't touch. Relying on
  CI for the full run.
