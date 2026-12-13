Last update: 2026-12-12. A bundle is a plain tar everywhere; mgmt refuses a gzipped upload with 400 bad_bundle (#1006).

# fix-bundle-gzip-1006

Issue #1006 (audit-2026-12, fuzzing): the API said a bundle is a "tar,
optionally gzipped", mgmt's readers gunzipped one by its magic bytes, but
hostd's `bundle.Unpack` reads a plain tar only. So a gzipped upload passed
every mgmt check, was placed, and failed on every host with `bundle:
unexpected EOF`. Maintainer decision (2026-12-13): option (b), one bundle
format everywhere; mgmt refuses a gzipped upload at deploy.

## What changed

- `hostd/bundle`: `UnpackSelect` takes the bundle bytes (its only caller
  passed a `bytes.Reader`; the `io.Reader` was for the gunzip stream) and
  refuses bytes that start with the gzip magic (`1f 8b`) by name:
  `bundle: gzip-compressed; a bundle is a plain tar: upload it
  uncompressed`. One check for hostd, mgmt, `compatflags.InBundle`,
  `features.RequiredByBundle` and `tw`, and a message that says what to
  change instead of the tar reader's `unexpected EOF`.
- `mgmt/bundle_files.go`: the gzip branch is gone; `bundleFiles` is
  `bundle.UnpackSelect` on the bytes. Every reader (`BundleConfig`,
  `BundleCrons`, `BundleQueues`, `BundleContainers`, `BundleStateful`)
  refuses a gzipped bundle, and the deploy and its dry run return
  `400 bad_bundle` (`BundleCrons` runs first in both paths).
- `api/openapi.yaml`: `CreateDeployment` and `DeploymentCreate.bundle` say
  a plain tar, never gzipped, and that a gzipped upload is `400 bad_bundle`;
  `GetDeploymentBundle` no longer lists an `application/gzip` response (the
  server has only ever sent `application/x-tar`). `make api` regenerated
  `mgmt/api/v1/api.gen.go` (the embedded spec) and
  `docs/contracts/mgmt-api.md`; the Go client did not change.
- `docs/errors.md` `bad_bundle`: "When" names a gzip-compressed bundle,
  "Fix" says to upload the tar uncompressed.
- `mgmt/fuzz_bundle_test.go` `FuzzBundleTar`: the gzip oracle is now "a
  gzipped bundle is refused whole, by every reader" (`refused`), checked
  on every input; the #1005 and #1006 gates are plain `t.Fatalf` and the
  `strictf` helper is gone (both findings are fixed). The committed seeds
  (`gzipped-1006`, the three #1005 ones) stay as the regression corpus.
- `scripts/fuzz.sh`: the `mgmt FuzzBundleTar` SKIP line is removed; the
  strict seed run passes.
- Tests: `bundle.TestUnpackRefusesGzip` (hostd), a `gzipped` case in
  `TestBundleFilesRefuseWhatUnpackRefuses`, and
  `TestAPIDeployRefusesGzippedBundle` (deploy and dry run are
  `400 bad_bundle` with a message naming gzip and "plain tar", nothing is
  assigned, the same tar uncompressed deploys to h1).
- `tw deploy` never gzipped a bundle (`cmd/tw/app.go`, `wranglerapp.go`:
  `bundle.Pack` → base64); the only `compress/gzip` uses under `cmd/tw` are
  release tarballs. Nothing to change in the CLI, `js/` or `templates/`.

## Notes

- `security/LEDGER.md` has no row for #1006 or gzip; left untouched.
- A deployment stored by an older mgmt with a gzipped bundle never ran
  (every host refused it); mgmt's readers now call it unreadable
  (`BundleStateful` → stateful, "bundle unreadable") instead of reading it.
- The fragment lists `upgrade: [protocol]` because `scripts/check-changes.sh`
  requires it for any change to `api/openapi.yaml`.

## Tests

Go 1.27.5, macOS arm64. The unit tests and the strict seed run were run on
the working tree that became commit 05e8b222 (same content); `make lint`
and `make test-pg` on that commit. Verbatim tails:

`make lint` (api-check, compat-check, changes-check, gofmt, go vet,
staticcheck, govulncheck, check-secrets):

```
check-secrets-test: ok (11 fixtures)
check-secrets: ok
### make lint exit=0
```

`go test -count=1 ./mgmt/ ./hostd/bundle/ ./cmd/tw/ ./hostd/mgmtapi/...`:

```
ok  	github.com/rosskukulinski/tailworks/mgmt	21.099s
ok  	github.com/rosskukulinski/tailworks/hostd/bundle	0.321s
ok  	github.com/rosskukulinski/tailworks/cmd/tw	19.743s
ok  	github.com/rosskukulinski/tailworks/hostd/mgmtapi	0.146s
?   	github.com/rosskukulinski/tailworks/hostd/mgmtapi/v1	[no test files]
```

`TW_FUZZ_STRICT=1 go test -count=1 -run '^FuzzBundleTar$' ./mgmt/`:

```
ok  	github.com/rosskukulinski/tailworks/mgmt	0.277s
```

Before the fix the same command failed on `seed#1` and the committed
`gzipped-1006` seed (`hostd's Unpack refuses this tar (bundle: unexpected
EOF) but mgmt reads a config out of it (#1006, gzip)`); the #1005 gates
already passed, so nothing else kept the SKIP line in `scripts/fuzz.sh`.

`TW_FUZZ_STRICT=1 go test -run '^$' -fuzz '^FuzzBundleTar$' -fuzztime=45s -parallel 2 ./mgmt/`
(a short real campaign, since the nightly fuzz run now includes this
target; the flat exec rate is CPU contention with lint and test-pg running
alongside):

```
fuzz: elapsed: 46s, execs: 31946 (0/sec), new interesting: 1 (total: 15)
PASS
ok  	github.com/rosskukulinski/tailworks/mgmt	46.507s
```

No new corpus file.

`TW_TEST_PG_NAME=tw-test-pg-1006 make test-pg`:

```
ok  	github.com/rosskukulinski/tailworks/mgmt	124.424s
full log: /tmp/tw-test-pg-1006.log
### make test-pg exit=0
```

Skipped: `make e2e-compat` (needs `$(TS_CREDS)/tailnet1_api.env`, a real
tailnet; the bundle `tw deploy` uploads is unchanged, so nothing it covers
moved). `make api-lint` (Redocly, not part of `make lint`) reports 5
errors and 1 warning, the same 5 and 1 as on origin/master's spec.
