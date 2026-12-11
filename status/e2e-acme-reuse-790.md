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
