# weekly-letsencrypt-1060 (issue #1060)

Test runs stop spending tailnet 1's Let's Encrypt budget; the certificate
suites run weekly on a dedicated tailnet 3.

## What changed

- `internal/acmecache/certs.go`: `TW_TEST_ACME=1` opt-in, read only by a
  `twtestacme` build (`CertsAllowed`, `SkipPrefetch` logs once at info),
  `SkipWithoutCerts(t)` for tests, `CertTailnet(name)` allows tailnet 3
  (`TW_E2E_TAILNET3`) only with `TW_TEST_ACME=1`.
- One guard each: `internal/mgmtd` `prefetchCert`, `netd.PrefetchCert`
  (covers public, tailnet.https and Service HTTPS nodes).
- Skips without `TW_TEST_ACME=1`: `TestE2EPublic`, `TestRealServiceHTTPS`
  (replaces `TW_E2E_SKIP_SVC_HTTPS`, removed), `TestE2EService/https`
  (subtest; the HTTP checks still run), e2e-compat `TailnetHTTPS` project
  subtests (today `ag-mcp-worker-auth`). `e2e-oauth` links over `http://`
  without it (a no-scheme link would make mgmt request a certificate at the
  handshake) and records a note.
- Makefile: `CERT_TAILNET` / `CERT_API_KEY_FILE` (default tailnet 1) for
  e2e-public, e2e-svc, e2e-compat.
- `.github/workflows/letsencrypt.yml` (Mondays 04:41 UTC + dispatch,
  release runner, concurrency group, issue "Weekly Let's Encrypt suites are
  failing" opened/closed on master); `scripts/ci-ts-creds-tailnet3.sh`.
- release.yml `tailnet`: `TW_CI_ALLOW_SKIP` `TestE2EPublic` /
  `TestRealServiceHTTPS`, no `TW_E2E_SKIP_SVC_HTTPS`.
- Docs: `docs/install-testing.md` (rule 6, tailnet 3 setup),
  `docs/RELEASING.md` (check the weekly run before tagging, secrets).

## Ran

- `make lint`: ok (includes go vet with every e2e tag).
- `make lint-docs test-docs`: ok.
- `make changes-check`: ok (no upgrade-relevant paths; no fragment).
- `go test ./internal/acmecache/ ./internal/mgmtd/ ./netd/ ./internal/tssvc/`: ok.
- `go test -tags twtestacme ./internal/acmecache/ ./netd/ ./internal/mgmtd/`: ok.
- `e2e/cliflow`: no test files (vet via make lint).

## Not run

- e2e-public, e2e-svc, e2e-compat, e2e-oauth, e2e-real: tailnet 1 is at
  the certificate limit, and tailnet 3 doesn't exist yet.
- letsencrypt.yml itself: needs the tailnet 3 secrets.

## Gaps

- e2e-linux / mac-linux / mac-linuxvm test the release tarballs
  (production builds), whose mgmt still prefetches its certificate on
  every `tw up` on tailnet 1.
- The weekly compat step names the TailnetHTTPS projects by ID
  (`TW_COMPAT_ONLY`); a new one must be added there.
