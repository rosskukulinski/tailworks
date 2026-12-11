Last update: 2026-12-10 16:20 PT. Real-tailnet suites share one Let's Encrypt account and certs dir (#790, option 1).

# Shared ACME account for real-tailnet suites (#790)

## What changed

- `internal/acmecache`: `LinkFrom(cache, dir)` makes a tsnet state dir's
  `certs` a symlink to a shared cache (default `~/.cache/tailworks-e2e/acme`,
  `TW_TEST_ACME_CACHE` overrides, empty turns it off) holding one ACME
  account key (created once, first process wins) and the certificates
  tailscaled writes. `Link(dir)` does the same from `$TW_TEST_ACME_CACHE`,
  only in a `-tags twtestacme` build (`hook_on.go`; a production build
  never links). Expired certs (not rewritten for 100 days) are pruned.
- Called before the node starts in `netd` (`Object.up`, every workload
  node) and `internal/mgmtd` (mgmt's node). Host nodes ask for no
  certificates.
- `e2e/cliflow`: binaries always built with `twtestacme`; `Env.Tw` sets
  `TW_TEST_ACME_CACHE` (if unset) for any command that names Tailscale's
  control, so `tw up`'s mgmt/hostd and anything started later inherit it.
  Covers e2e-svc, e2e-public, e2e-compat, e2e-mac, e2e-multi, e2e-oauth.
- `internal/tssvc/real_https_test.go`: its nodes link the cache directly.
- `docs/install-testing.md`: safety rule 5.

## Why the whole certs dir, not the whole state dir

Test nodes are ephemeral, get per-run names, and are deleted by ID after
each run, so a kept tailscaled state would be stale every time. Only the
certs dir is worth keeping: the account key (registrations: 10 per IP per
3 h) and the certificates of names every run uses (Services such as
`svc:ttest-svc-hello`, `svc:ttest-tssvc`: 5 identical certs per week).
Sharing only that dir means no stale node state to handle.

## Finding: the "hang" was also the duplicate-certificate limit

A direct ACME probe with the account key on 2026-12-10 16:1x PT:
`ttest-tssvc.tail7906d5.ts.net` → 429 "too many certificates (5) already
issued for this exact set of identifiers in the last 168h0m0s, retry after
2026-12-12 02:18:29 UTC". x/crypto/acme waits out a 429's Retry-After
(here 26 h) without logging, which is the "hangs until the client timeout,
no 429 logged" symptom in the issue. So `TestRealServiceHTTPS` can't get a
new certificate for its Service until 2026-12-12 02:18 UTC; after the next
issuance the cached certificate is reused.

## Tests

All on mini, tailnet 1, 2026-12-10 PT. No tailnet policy changes beyond
what the suites add themselves.

- `TestRealServiceHTTPS` with an early version (account key copied, not the
  certs dir): run 1 "registered ACME account." (36 s for the cert); run 2
  "already had ACME account." then LE's transient 404 "No such
  authorization" (the CreateOrder 404 `netd/certprefetch.go` already
  retries); run 3 "already had ACME account.", PASS. Run 4 hung: the
  duplicate-certificate limit above (killed; its leftover
  `svc:ttest-tssvc` and two ephemeral `ttest-tssvc-6347f9-*` devices
  deleted by hand via the API).
- `TestE2EService` (e2e/svc), shared certs dir:
  - run 1: PASS (97 s). mgmt's and the workload node's `certs` were symlinks
    to the cache; the workload node's cert and then the Service's
    (`ttest-svc-hello`) landed in the cache, no new account. The https://
    step (#761's CLI path) passed: first https answer 71 s after the http
    one, caller identity checked. mgmt's prefetch hit LE's transient 404.
  - run 2: PASS (30 s). https:// answered 113 ms after http: the cached
    Service certificate was used. Cache files byte-identical before/after
    (account key and Service cert: no new registration, no new issuance).
- `TestRealService`: PASS.
- `TestE2EReplicas`: FAIL twice in a row at the scale-down step (no 3
  consecutive answers from the remaining replica within 3 min, over plain
  http; no certificate involved), then PASS three times in a row: once with
  the hook off (`TW_TEST_ACME_CACHE=`), then off and on again. Looks like a
  flake in the scale-down step, not this change.
- `TestRealServiceHTTPS` can't pass until 2026-12-12 02:18 UTC (the 5/week
  limit for `ttest-tssvc`); after its next issuance the cert is cached.
- `go test ./internal/acmecache` (with and without `-tags twtestacme`): ok.
- `make lint`: ok. `make test` (mbp): 3 failures in untouched code
  (`TestUpgradePlanGolden`, `TestWarmKeyRefillRespectsThrottle`,
  `TestFenceClosesOpenWebSockets`); each passed on a local rerun.
- Not run: e2e-public, e2e-compat, e2e-mac, e2e-multi, e2e-oauth (they get
  the same cliflow wiring; e2e-svc exercises it end to end).

## Gaps

- Suites whose daemons run on another machine (e2e-linux, e2e-linuxvm,
  e2e-mbp via `Env.Exec`) don't get the hook: the variable is set only in
  the local test process.
- Concurrent requests for the same name from two processes can still both
  issue (tailscaled's lock is per process); last write wins in the cache.
