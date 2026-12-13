Last update: 2026-12-12 PT. Fix #1007: a `_redirects` path destination can no longer become `//host/...`.

# fix-redirects-capture-offsite-1007

## What changed

- `hostd/gen/js/assets.js`: new `onSite(to)`, called from `matchRedirect`
  on the filled destination. When `to` starts with `/`, runs of `/` and `\`
  in the path part (before any `?`) collapse to one `/`, as Cloudflare's
  `normalizeRedirectTarget` does. External (`http(s)://`) destinations are
  unchanged. It applies to 200 rewrites too (their target is resolved
  against the request URL, so `//host/x` would have looked up `/x`).
- `hostd/gen/assets_test.go` `TestAssetsRedirects`: rule
  `/strip/* /:splat 302`, cases `/strip//evil.example/x` ->
  `/evil.example/x` and the same with `?q=1`. Without the fix both fail
  with `Location: //evil.example/x...`.
- `changes/fix-redirects-capture-offsite-1007.md` (kind: security).

- `hostd/gen/js/test/assets-router.test.mjs` (landed from #952 while
  this PR was open; its CI run failed on the merge): the
  `path-destination-off-site` gate is gone. The property "a redirect to a
  path destination stays on this site" and the committed example
  (`/docs//evil.example/x` -> `/evil.example/x`) are plain assertions, moved
  above the findings section. New `destModel` (the slash collapse) is
  applied in the model of the redirect property and the capture round-trip
  property; `fillModel` (also used for `_headers`) is unchanged.

## Tests

- Merge of origin/master after #1008 landed: one conflict, the header
  comment of `assets-router.test.mjs` (both branches rewrote the "findings
  are gated" line); resolved to say no finding is open. After it:
  `TW_FUZZ_STRICT=1 node --test hostd/gen/js/test/assets-router.test.mjs`
  14 pass, 0 fail; `node --test hostd/gen/js/test/*.test.mjs` 16 pass.
  Go packages could not build locally (disk full again); CI covers them.

- `TW_FUZZ_STRICT=1 node --test hostd/gen/js/test/assets-router.test.mjs`:
  10 pass. The 3 failures are the #1008 gate (`html-redirect-dead-end`),
  as expected until #1008 lands. Same with `TW_PROP_RUNS=2000`.
- `node --test hostd/gen/js/test/*.test.mjs`: 15 pass, 0 fail (only the
  #1008 known gap reported). `npm test`: ok.
- First CI run (before the test file was on this branch) failed in
  test-js on exactly the model this PR changes; fixed above.

- `go test ./hostd/gen -run TestAssetsRedirects -count=1 -v`: PASS (after
  `npm ci` / `make deps`); FAIL with `onSite` removed, as expected.
- `go test -count=1 ./hostd/gen`: ok.
- `make lint`: passed (gofmt, vet, staticcheck, govulncheck, api/compat/
  changes checks). `make changes-check`: ok.
- `make test`: the machine's disk was full (a few hundred MB free, shared
  with other agents), so 7 packages failed to build/link (`no space left on
  device`). Rerun alone: `internal/hostdrun`, `internal/mgmtd`,
  `hostd/bundle`, `mgmt`, `cmd/tw-mgmt` ok. `hostd` fails only in
  `TestR2Streaming` (large object write) and container tests
  (`capacity_exhausted`: scratch sized from free disk); `cmd/tw` fails to
  link. All disk-space, unrelated to the asset router. Relying on CI.
- Skipped: `make e2e-compat` (needs real-tailnet credentials). No fuzz
  target touched.
