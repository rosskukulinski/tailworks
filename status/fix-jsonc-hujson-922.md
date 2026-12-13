Last update: 2026-12-12. hostd parses JSONC with hujson, as tw and mgmt do; StripJSONC is gone (issue #922, audit FZ-02).

# fix-jsonc-hujson-922

Issue #922 (audit-2026-12, fuzzing FZ-02): `wrangler.jsonc` and
`tailworks.jsonc` were read by two JSONC parsers. The CLI's schema check and
mgmt's bundle readers used hujson; hostd (and the CLI's wrangler config
reader) used a hand-rolled stripper, `bundle.StripJSONC`, which accepted
documents hujson refuses, so mgmt could refuse a bundle hostd would have
run. The maintainer's decision (2026-12-13, option a): one parser, hujson,
everywhere.

## What changed

- `hostd/bundle/jsonc.go` (new): `StandardJSON(b)` returns a JSONC document
  as standard JSON through `hujson.Standardize` (on a copy: hujson rewrites
  comment bytes in place, and `b` is the file as shipped in the bundle);
  `UnmarshalJSONC` is `StandardJSON` then `encoding/json`. The error for a
  document that is not JSONC is hujson's, which names the line and column;
  when appending one newline would have made the document parse, the error
  adds `(a // comment on the last line needs a newline after it)`, the one
  lenience of the old stripper a real config may have relied on.
- `hostd/bundle/bundle.go`: `Parse` standardizes each config once (`wj`,
  `tj`) and hands that to every reader (`hasAssetsConfig`, `parseStores`,
  `parseQueues`, `parseWorkflows`, `parseAssets`, `parseServices`,
  `container.Parse`); `StripJSONC` and the old `UnmarshalJSONC` are
  deleted. `queues.go` (`refuseNodeQueues`), `d1.go` (`D1Databases`) and
  `workflows.go` (`parseWorkflows` now takes standard JSON) follow. Every
  other caller (`cmd/tw`, `hostd/hostdtest`, `internal/esbundle`, e2e)
  keeps calling `bundle.UnmarshalJSONC`, unchanged in signature.
- Bounds, found while making the change (see Findings): `StandardJSON`
  refuses a document over `MaxJSONC` (1 MiB) or with more than
  `maxJSONCBrackets` (100000) `[` and `{` bytes before hujson parses it.
  `docs/limits.md` has the row.
- `hostd/bundle/fuzz_jsonc_test.go`: `FuzzStripJSONC` (the differential,
  lenient by default, strict with `TW_FUZZ_STRICT=1`) is now
  `FuzzUnmarshalJSONC`, a plain conformance check, always strict: hostd's
  reader accepts exactly the documents hujson + encoding/json accept, with
  the same value; every `json.Valid` document among them; and what hujson
  refuses hostd refuses with a line and column. The three inputs the
  differential found are its committed corpus,
  `hostd/bundle/testdata/fuzz/FuzzUnmarshalJSONC/{leading-comma-array-922,
  leading-comma-object-922,eof-line-comment-922}`.
- `hostd/bundle/jsonc_test.go` (new): `TestUnmarshalJSONC` (comments,
  trailing commas, CRLF, an end-of-file comment with its newline, brackets
  and `//` inside strings; the input is left unmodified),
  `TestUnmarshalJSONCRefusals` (the exact error text for the three found
  inputs and five more, the hint only where a newline would have helped,
  and the file name through `Parse` for wrangler.jsonc, tailworks.jsonc, the
  node-runtime path and `D1Databases`), `TestStandardJSONBounds`.
- Harness gates that logged the #922 divergence are gone, so those oracles
  are strict now: `mgmt/fuzz_bundle_test.go` (`hujsonRefuses`, the `gap`
  branches; the EOF-comment seed stays as a regression input),
  `internal/compatflags/fuzz_wrangler_test.go` (the `#922 shape` seed
  stays: hostd refuses it, so `InBundle` reports no flags).
- `scripts/fuzz.sh`: the `hostd/bundle FuzzStripJSONC #922` SKIP line is
  removed.
- `security/LEDGER.md`: row `H-jsonc-two-parsers` edited in place to
  **fixed**, with the tests. `security/audit-2026-12/fuzzing.md`: FZ-02
  heading says FIXED (#922) and a bullet records how.
- `docs/tailworks-jsonc.md`: the JSONC sentence now says the three readers
  share one parser and names the one rule (a `//` comment on the last line
  needs a newline after it). `changes/fix-jsonc-hujson-922.md`: `kind: fix`,
  notes the stricter parsing.

## What became stricter

Everything hujson refuses that `StripJSONC` accepted. The differential's
seeds and a probe of hujson on them show exactly these shapes:

- a leading comma: `[,]`, `{,}` (the stripper dropped the comma and read
  `[]`, `{}`);
- a `//` comment on the last line without a newline after it: `{"a":1}//`
  and `{...}\n// end` with no trailing newline (the stripper ended the
  comment at EOF).

Both are now refused with the file, line and column, for example
`bundle: wrangler.jsonc: hujson: line 4, column 1: parsing comment:
unexpected EOF (a // comment on the last line needs a newline after it)`;
`tw deploy`/`tw dev` report the wrangler file the same way
(`cmd/tw/wranglerapp.go` prefixes the file name). Everything else the
stripper refused (`{"a":1,,}`, `'x'` strings, an unterminated `/*`, a
second top-level value) hujson refuses too, and everything wrangler allows
(comments anywhere else, trailing commas, CRLF) still parses. mgmt already
refused such a bundle at the deploy (its readers used hujson), so no
deployed app reads differently after an upgrade. A scan of every
`wrangler.json`, `wrangler.jsonc` and `tailworks.jsonc` on this machine (the
repo's templates, testdata and e2e fixtures plus the cached upstream
projects of `e2e-compat`, 904 files) found none the new reader refuses.

## Findings

- hujson's parser recurses once per nesting level, about 1 KiB of stack
  each, and a goroutine whose stack passes 1 GiB kills the process (a fatal
  error, not a panic). Measured here: 10k deep 16 MiB, 100k deep 128 MiB,
  250k deep 256 MiB, 1M deep a fatal stack overflow. Its syntax tree costs
  about 200 times the input: a 1 MiB `1,1,1,…` 210 MiB, 8 MiB 1.5 GiB.
  encoding/json, what hostd used, stops at depth 10000 with an error. So
  adopting hujson unguarded would have let a hostile bundle (B4) take hostd
  down; `StandardJSON` bounds the document to 1 MiB and 100k `[`/`{` bytes
  (nesting can't exceed them) before parsing. The largest real config among
  904 is 17 KB; Cloudflare's own platform caps (128 vars of 5 KB) fit in
  1 MiB.
- mgmt has the same exposure today: `bundleFiles` reads a config file of
  any size out of the 64 MiB bundle and `mgmt/bundle.go`,
  `placement_service.go`, `queues.go` and `servicebind.go` call
  `hujson.Standardize` on it directly. Not changed here (the issue is
  hostd's parser); filed separately, with the fix being to call
  `bundle.StandardJSON` from those sites.

## Tests

All on this branch (origin/master `ee22b5d1` merged in at the start; no
later merge needed, the tree is clean against it), with go 1.27.5 on
macOS/arm64, `npm ci` + `make js-build` done (`make deps`).

- `make lint`: `check-secrets: ok`, exit 0 (the tail):

      go vet -tags e2emultimgmt ./e2e/multimgmt/...
      check-secrets-test: ok (11 fixtures)
      check-secrets: ok

  `sh scripts/check-changes.sh` after adding the fragment:
  `check-changes: ok (no upgrade-relevant paths changed)`;
  `go run ./internal/catalog/changes validate changes/fix-jsonc-hujson-922.md`
  passes.
- `go test -count=1 ./hostd/bundle/ ./hostd/ ./cmd/tw/ ./mgmt/`:

      ok  	github.com/rosskukulinski/tailworks/hostd/bundle	0.284s
      ok  	github.com/rosskukulinski/tailworks/hostd	300.114s
      ok  	github.com/rosskukulinski/tailworks/cmd/tw	144.097s
      ok  	github.com/rosskukulinski/tailworks/mgmt	25.627s

- Strict seed runs of the harnesses this touches:
  `TW_FUZZ_STRICT=1 go test -count=1 ./hostd/bundle/ ./internal/compatflags/`
  → both `ok`; `TW_FUZZ_STRICT=1 go test -count=1 -run '^FuzzBundleReaders$'
  -v ./mgmt/` → `PASS`. (`TW_FUZZ_STRICT=1 go test -run '^Fuzz' ./mgmt/`
  still fails on `FuzzV1Spec`, #1045, which is on fuzz.sh's SKIP list and
  unrelated; the default run `go test -run '^Fuzz' ./mgmt/` is `ok`.)
- `go test -count=1 ./docs/` → `ok` (`TestLimitsDocCitations` sees the new
  limits row).
- `go vet -tags e2ecompat ./e2e/compat/` and `go vet -tags e2edataplane
  ./e2e/dataplane/`: clean (callers of `bundle.UnmarshalJSONC` that `make
  lint` doesn't vet).
- Real configs: a throwaway program ran `bundle.UnmarshalJSONC` over every
  `wrangler.json`, `wrangler.jsonc` and `tailworks.jsonc` under the repo and
  `~/.cache/tailworks-compat` (the upstream projects `e2e-compat` runs):
  `904 config files, 0 refused`.
- `make templates-typecheck`: not run, no template or binding changed.
