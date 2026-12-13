Last update: 2026-12-12 PT. html_handling redirects keep the encoded path (issue #1008).

# fix-assets-html-redirect-1008

## What changed

- `hostd/gen/js/assets.js`: `resolve()` still works on the decoded path,
  but its redirect target is now re-encoded segment by segment
  (`encodePath`: `split("/").map(encodeURIComponent).join("/")`) before it
  becomes the `Location`. This is what Cloudflare's asset worker does
  (workers-shared `asset-worker/src/handler.ts`, `encodePath` on the
  html_handling destination). `%` stays `%25`, `?` is `%3F`, `#` is `%23`,
  non-ASCII is percent-encoded UTF-8; the request's query is kept as
  before. `_redirects` destinations are untouched (the tenant writes them
  encoded; issue #1007's logic is not touched). `serveFile` reuses the
  same helper for the disk URL it already built that way.
- `hostd/gen/js/test/assets-router.test.mjs`: the `html-redirect-dead-end`
  gate is gone. The property "an html_handling redirect chain ends at a
  file" is a plain assertion, and the two committed examples became
  regression tests for all three html_handling modes: `/100%25.html`,
  `/q%3F.html`, `/a%23b.html`, `/caf%C3%A9.html` (and lowercase
  `%c3%a9`), `/%E6%97%A5/index.html`, `/%E6%97%A5`, and a query kept.
  Each checks the exact `Location` and that it answers 200. The #1007
  gate (`path-destination-off-site`) is unchanged.
- `hostd/gen/assets_test.go`: `TestAssetsHTMLRedirectEncoded` drives the
  same cases through workerd (assets-only project, one subtest per mode),
  following each Location back to the file. Fails before the fix
  (`failed to parse Location header "/100%"`).
- `changes/fix-assets-html-redirect-1008.md` (kind `fix`).

## Tests

- `node --test hostd/gen/js/test/*.test.mjs`
  ```
  ℹ tests 16
  ℹ pass 16
  ℹ fail 0
  ```
  With the old `assets.js` the four html_handling tests fail (pass 10, fail 4).
- `TW_FUZZ_STRICT=1 node --test hostd/gen/js/test/assets-router.test.mjs`
  ```
  ℹ pass 13
  ℹ fail 1
  ✖ finding: a splat starting with a slash makes a path destination protocol-relative
    AssertionError [ERR_ASSERTION]: path-destination-off-site: /docs//evil.example/x redirects to //evil.example/x (issue #1007)
  ```
  Only the #1007 gate fails under strict, as expected; nothing html_handling.
- `go test -count=1 ./hostd/gen/... ./hostd/bundle/...`
  ```
  ok  	github.com/rosskukulinski/tailworks/hostd/gen	55.363s
  ok  	github.com/rosskukulinski/tailworks/hostd/bundle	0.300s
  ```
- `make lint`: exit 0 (`check-changes: ok (no upgrade-relevant paths changed)`, `check-secrets: ok`).

## Left out

- Full `make test` (shared, loaded machine; the targeted suites above cover the change).
- `make e2e-compat`: needs tailnet API credentials (it prints SKIPPED without them); not run.
