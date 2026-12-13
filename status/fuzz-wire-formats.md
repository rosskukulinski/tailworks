# fuzz-wire-formats: fuzz harnesses for kvwire, oci, nodecert and r2wire

Last update: 2026-12-12 PT. Second-wave harnesses of the December 2026
audit (security/audit-2026-12/fuzzing.md §5) for #936, #938, #939 and #946:
eleven targets in four files, two one-line fixes landed with them, three
findings filed (#998, #999, #1000).

## What changed

- `internal/kvwire/fuzz_kvwire_test.go` (#936): `FuzzDecode`,
  `FuzzEncodeDecode`, `FuzzFoldPage`.
- `internal/oci/fuzz_oci_test.go` (#938): `FuzzParseManifest`,
  `FuzzParseRef`, `FuzzVerifier`; `internal/oci/oci_test.go`: `TestParseRef`,
  `TestValidators`, `TestParseManifest`, `TestVerifier` (the package had no
  tests).
- `internal/nodecert/fuzz_nodecert_test.go` (#939): `FuzzVerifyMutated`,
  `FuzzSignVerify`, `FuzzDecode`.
- `internal/r2wire/fuzz_refs_test.go` (#946): `FuzzAdd`, `FuzzJournal`. The
  issue asked for `Newer` and an encoder; the package has neither (store-r2.js
  is the only writer), so the harness carries a small writer of store-r2.js's
  entry shapes and checks the readers against a reference replay (noted on
  #946).
- Fixes (one line each, with a unit test): `internal/kvwire/kvwire.go`
  `CheckMetadata` refuses metadata that is not UTF-8 (`json.Valid` does not
  check the encoding; `Encode` rewrote the bytes to U+FFFD, storing what was
  not checked); `internal/nodecert/nodecert.go` decodes each base64url field
  canonically (the re-encoding must equal the text; base64 alone accepts
  non-zero padding bits and ignores line breaks), so a certificate has one
  wire form (`TestCanonicalText`).
- `changes/fuzz-wire-formats.md`: release-note fragment (fix) for the two.
- Saved inputs (committed seeds): `internal/kvwire/testdata/fuzz/FuzzDecode/`
  (#998), `internal/oci/testdata/fuzz/FuzzParseRef/` (four, #999),
  `internal/r2wire/testdata/fuzz/FuzzAdd/` (three, #1000),
  `internal/nodecert/testdata/fuzz/FuzzVerifyMutated/` (one) and `FuzzDecode/`
  (two: a padding-bit variant and an inserted CR; fixed here; regression
  corpus).

Every harness has a `miss` helper: an oracle miss is logged by default so
the seed run (`make test`) stays green, and fatal with `TW_FUZZ_STRICT=1`.
Campaigns were run with `TW_FUZZ_STRICT=1`.

## Oracles

| Target | Oracle |
| --- | --- |
| kvwire `FuzzDecode` | never panics; an accepted entry has the v1 layout, re-encodes to an entry that decodes the same (Decode∘Encode∘Decode = Decode), and carries a key and metadata the writer's checks accept; `Fold` refuses exactly what `Decode` refuses |
| kvwire `FuzzEncodeDecode` | `Decode(Encode(h, v)) = (h, v)` for every header `CheckKey`/`CheckMetadata` accept; expiration, delete flag, value and every UTF-8 field round-trip for any header |
| kvwire `FuzzFoldPage` | a journal of well-formed entries (records → `Encode`) folds to a reference replay (last put wins, delete removes, expired at `now` left out); `Page` is byte-sorted, under prefix, after cursor, at most limit (`MaxListKeys` when out of range); the cursors from "" walk every key exactly once and `next` is "" only on the last page |
| oci `FuzzParseManifest` | never panics; an accepted document is ≤ `MaxManifest`, schemaVersion 2, a manifest media type agreeing with a manifest Content-Type, an index (no config/layers) or an image manifest (config), every `Refs()` digest valid with size ≥ 0; re-marshal and re-parse gives the same document; `ForPlatform` picks the first linux manifest of its arch |
| oci `FuzzParseRef` | never panics; registry is a host[:port] of the distribution grammar, repository passes `ValidName` (namespaced on docker.io), tag/digest pass their validators, `Reference()` prefers the digest; `ParseRef(r.String()) == r`, `Normalize(s) == r.String()`, `Normalize` idempotent (also on what does not parse) |
| oci `FuzzVerifier` | accepts iff sha256 matches and (size < 0 or size == length), whole / byte-at-a-time / EOF-with-data / fuzzed chunking agree; accepted reads are the stream with `N()` its length; refusals wrap `ErrDigestMismatch` and stay refused |
| nodecert `FuzzVerifyMutated` | the issued certificate verifies exactly inside its window (`at < exp`, `at + 300 ≥ iat`), `ErrExpired` outside, `ErrNodeID` for another node, `ErrSignature` under another key, `ErrMalformed` for a key of the wrong length; any payload or signature byte flipped or appended is refused; any wire byte flipped is refused (canonical text) |
| nodecert `FuzzSignVerify` | `Sign` fails iff lim is present and not JSON; `Decode(Sign(p))` is p (V = 1, lim compacted); `Verify` accepts iff object and node are named and the clock is in the window (`ErrMalformed` / `ErrExpired` otherwise), and refuses another node and another key |
| nodecert `FuzzDecode` | never panics; an accepted payload part is canonical base64url of what it decoded to, and re-marshals and decodes again; no string but the issued certificate verifies; what `Verify` accepts `Decode` reads |
| r2wire `FuzzAdd` | `Fold.Add`/`Refs.Add` never panic, agree on what is an entry and on `ErrNewer` (only for JSON that parses); replaying an entry twice changes nothing; `Objects()` strictly key-ordered inside the prefix/after window; `Referenced() ⊆ Want` |
| r2wire `FuzzJournal` | a journal of well-formed entries (records rendered in store-r2.js's shapes, with and without `v`) is accepted entry by entry and folds to a reference replay, for live objects (key order, window, row fields) and referenced blobs (live objects' blobs plus parts of uploads neither completed nor aborted, ∩ Want) |

## Findings

| Issue | Where | Severity | Status |
| --- | --- | --- | --- |
| #998 | `kvwire.Decode` applies none of the writer's checks: an entry with an empty key, `.`, `..`, an over-long key or non-JSON metadata folds into a live item the API can list but never get or delete | Low | filed, `needs-decision` (skip vs refuse vs check at `store/append`); harness logs the miss |
| #999 | `oci.ParseRef` takes the registry host as written (`a b.c/x`, `.com/x`, `a_b-c.d/x`, `ghcr.io#evil/x` parse); the host becomes the origin of every registry URL and a `Normalize` alias key | Low | filed, `agent-ready`; harness logs the miss |
| #1000 | `r2wire.Fold` and `r2wire.Refs` decode different structs, so an entry with a wrong-typed field breaks the listing or the sweep but not both; `ErrNewer` is decided differently too | Low | filed, `agent-ready`; harness logs the miss |
| fixed | `kvwire.CheckMetadata` accepted invalid UTF-8 inside a JSON string, which `Encode` then rewrote to U+FFFD | Info | fixed here |
| fixed | `nodecert` accepted non-zero base64 padding bits and ignored line breaks, so one certificate had several wire texts (wire byte 221 `Q`→`Y` of the issued certificate still verified; payload `e31` decoded as `e30`; a payload with an inserted CR decoded) | Info | fixed here (canonical decode) |

## Commands run

- `go test -count=1 ./internal/kvwire/... ./internal/oci/... ./internal/nodecert/... ./internal/r2wire/...`: ok (4 packages).
- `TW_FUZZ_STRICT=1 go test -count=1 -run '^Fuzz' <same packages>`: nodecert ok;
  kvwire `FuzzDecode`, oci `FuzzParseRef` and r2wire `FuzzAdd` fail on the
  committed seeds of #998, #999 and #1000, as documented in the harnesses.
- Campaigns (`TW_FUZZ_STRICT=1 go test -run '^$' -fuzz '^<Name>$' -fuzztime 45s -fuzzminimizetime 10s -parallel 4 ./<pkg>/`):

  | Target | Result |
  | --- | --- |
  | kvwire `FuzzDecode` | found #998 in 0.07 s (saved input); with the two writer-check oracles downgraded to logs for the run: 5.40M execs, clean |
  | kvwire `FuzzEncodeDecode` | 1.39M execs, clean (after the `CheckMetadata` fix; the seeded `"\xff"` metadata failed before it) |
  | kvwire `FuzzFoldPage` | 506k execs, clean |
  | oci `FuzzParseManifest` | 5.97M execs, clean |
  | oci `FuzzParseRef` | seeds fail on #999; with the host-grammar oracle downgraded for the run: 3.14M execs, clean |
  | oci `FuzzVerifier` | 1.80M execs, clean |
  | nodecert `FuzzVerifyMutated` | found the canonical-form miss at 4.4 s (saved input); with a strict base64 decoder: 457k execs, clean; with the canonical decode and the new insertion oracle: 835k execs, clean |
  | nodecert `FuzzSignVerify` | 16.8 s: a harness false alarm (the UTF-8 guard checked the concatenation of fields; `"\xc8"` + `"\xa2"` is valid together), fixed and its input dropped; after: 730k execs, clean |
  | nodecert `FuzzDecode` | found the non-canonical payload `e31` at 0.7 s (saved input); with a strict base64 decoder it then found an inserted CR at 37 s (base64 ignores line breaks; saved input), which the canonical decode refuses; after that: 7.45M execs, clean |
  | r2wire `FuzzAdd` | seeds fail on #1000; with the two agreement oracles downgraded for the run: 5.35M execs, clean |
  | r2wire `FuzzJournal` | 375k execs, clean |

- `go run ./internal/catalog/changes validate changes/fuzz-wire-formats.md`: ok.
- `make lint`: ok (api-check, compat-check, changes-check, gofmt, vet, staticcheck, vulncheck, check-secrets); a first run failed on staticcheck SA4006 in the oci harness (a `want` assigned and never compared), fixed.

## Skipped

- `make test`: not run here (several branches were being built on the same
  machine); CI runs it on the PR. The four packages pass alone.
- `make e2e-compat` (containers, from #938): needs a tailnet and a real host;
  the oci change is test-only.
