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

## Not done here

- The issue's JS property-test step (drop the `path-destination-off-site`
  gate in `hostd/gen/js/test/assets-router.test.mjs`) can't be done: that
  file comes from #952 (branch `fuzz-js-assets`), which isn't on master or
  on the remote. With this fix the property holds, so #952 can land it as a
  plain assertion with no gate. Noted on #952.

## Tests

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
