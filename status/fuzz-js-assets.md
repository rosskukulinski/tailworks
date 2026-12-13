Last update: 2026-12-12 PT. Property tests for the asset router and the Go ↔ JS pattern differential landed (issue #952); two findings filed (#1007, #1008), gated with `TW_FUZZ_STRICT` like the Go fuzz harnesses.

# fuzz-js-assets: JS property tests for the asset router, Go ↔ JS pattern differential

Issue #952 (audit 2026-12, workstream `fuzzing`, draft `fuzzing-30`;
plan: `security/audit-2026-12/fuzzing.md` §2.9 and §5). The router Worker
`hostd/gen/js/assets.js` had unit tests only through workerd
(`hostd/gen/assets_test.go`), nothing property-based, and nothing checked
that the regexps `hostd/bundle/assetrules.go` `compilePattern` emits mean
the same thing to JavaScript's `RegExp` (the only engine that runs them in
production) as to Go's `regexp` (the oracle of `fuzz_assetrules_test.go`).

## What's built

- `hostd/gen/js/test/assets-router.test.mjs`: fast-check properties over
  the real router module. The loader inlines a random manifest and config
  where workerd embeds the two JSON modules (one module instance per
  distinct pair, imported as a `data:` URL), drives `fetch(req, env, ctx)`
  with real `Request`s and a fake `FILES` disk service that logs every
  path it is asked for. Properties (150 runs each by default;
  `TW_PROP_RUNS=N` for a campaign):
  - a request never throws, every status is one the router documents
    (200, 301–303, 307, 308, 304, 404, 405), a MISS only in router mode and
    every router-mode 404 is a MISS, other methods get 405 `Allow: GET,
    HEAD` (or a MISS), a 200 body is a manifest file, and the disk is only
    ever asked for a manifest file;
  - a request that matches no `_redirects` or `_headers` rule gets exactly
    the response (status, headers, body) of a router with no rules;
  - `run_worker_first` beats `_redirects`; the first matching redirect
    rule wins (also over a file at that path) with the documented status,
    `Location` = destination with the captures filled in once and the
    request's query kept unless the destination has its own; a 200
    rewrite to a manifest file serves that file;
  - `_headers`: a rule's header replaces the router's default, several
    rules' values for one header join with `, `, `! Name` removes it
    (whoever set it), modelled independently of `applyHeaders`;
  - placeholder and splat captures round-trip into the destination,
    substituted once (a capture holding `:id` is not expanded again); a
    name the pattern does not capture and a port (`:8443`) stay;
  - `ETag` / `If-None-Match`: the file's ETag, `W/` it, `*` and a list
    holding it give 304; another value gives the file;
  - a `Location` never carries CR or LF.
  The rule regexps are compiled by a JS twin of `compilePattern`, pinned to
  Go's output on every fixture pattern.
- `hostd/bundle/assetrules_jsdiff_test.go` (`TestAssetRulesJSDifferential`)
  and `hostd/bundle/testdata/assetrules-jsdiff.json`: from a fixed seed,
  311 patterns `ParseRedirects` accepts (literals with regexp
  metacharacters, placeholders, one splat, dot segments, `%2F`,
  placeholder look-alikes, non-ASCII) and 1,200 request paths (filled,
  mutated, random, the pattern itself, `/`, empty), each with Go's
  `regexp` answer (match and named captures). The test (a) fails when the
  committed fixture is stale (`-update` rewrites it), (b) runs `node` on
  the same inputs and reports every divergence (skips with a message when
  node is not on PATH), and (c) records three known divergences: RE2's `.`
  matches `\r`, U+2028 and U+2029, JavaScript's does not; `url.pathname`
  never carries them (the URL parser strips CR and percent-encodes the
  other two), so the router never sees them.
- `hostd/gen/js/test/assetrules-differential.test.mjs`: replays the fixture
  under `node --test`: every `re` compiles, every path answers as Go did
  (match and captures), ≥ 1,000 cases; the known divergences hold and
  their strings do not survive URL parsing.
- `Makefile`: `test-js` runs `node --test hostd/gen/js/test/*.test.mjs`.
- `package.json`: `fast-check` 4.11.0 (MIT; one dependency, `pure-rand`)
  as a root dev dependency; lockfile regenerated with npm 10.9.11
  (CI's npm 10 rejects npm 11 lockfiles).

## Findings

Both reproduced on the pinned workerd through the `hostd/gen` assets
harness before filing; neither changes production code here. Each has a
committed example test and a property, gated: by default a diagnostic
line (`# known gap, TW_FUZZ_STRICT=1 fails it: …`), with
`TW_FUZZ_STRICT=1` a failure, as the Go harnesses do.

- #1007 (Low, `security`, `agent-ready`): a `_redirects` path destination
  that starts with a capture (`/docs/* /:splat`) becomes protocol-relative
  when the capture starts with `/` or is empty: `GET /docs//evil.example/x`
  → `302 Location: //evil.example/x`, an open redirect. Cloudflare's rules
  engine (`workers-shared/asset-worker/src/utils/rules-engine.ts`,
  `normalizeRedirectTarget`) collapses runs of `/` and `\` in a relative
  destination after substitution; `assets.js` does not. Gate key
  `path-destination-off-site`.
- #1008 (Low, `bug`, `agent-ready`): html_handling redirects carry the
  decoded path: file `100%.html` → `GET /100%25.html` → `307 Location:
  /100%` (invalid escape; the next request 404s), `q?.html` → `/q?`,
  `a#b.html` → `/a#b`; a non-ASCII name is sent as raw UTF-8 by workerd
  and makes Node's `Headers` throw (`ByteString` > 255), which is how the
  property first saw it. Gate key `html-redirect-dead-end`.

Observations, not filed: a `_redirects` or `_headers` rule with non-ASCII
characters in its pattern never matches (rules match the percent-encoded
path as sent; the comment in assetrules.go says so); drop-trailing-slash
redirects `/x.html/` twice (`/x.html`, then `/x`), which is why the
redirect-chain property follows up to four hops.

## Commands run

- `node --test hostd/gen/js/test/*.test.mjs`: 15 tests pass in ~1.3 s
  (two known-gap diagnostics); 20 further runs with random seeds and one
  `TW_PROP_RUNS=500` campaign: 0 failures.
- `TW_FUZZ_STRICT=1 node --test hostd/gen/js/test/assets-router.test.mjs`:
  exactly the gated tests fail (the two properties and three committed
  examples for #1007 and #1008).
- `go test -count=1 ./hostd/bundle/... ./hostd/gen/...` (after `make js-build`;
  a fresh worktree has no `@tailworks/tailnet` dist and `hostd/gen` fails
  to bundle without it): `ok hostd/bundle 0.321s`, `ok hostd/gen 29.388s`,
  on the tree merged with `origin/master` (2b3eecc7).
- `make lint`: passes on the merged tree (gofmt, vet, staticcheck, govulncheck "No vulnerabilities found", api/compat/changes checks, check-secrets ok); a first run flagged SA6000 (a `regexp.MatchString` in the generator loop), fixed by hoisting the regexp, which leaves the fixture unchanged.
- Not run: the full `make test` (CI), `make e2e-compat` (needs the
  network for the Cloudflare projects).
