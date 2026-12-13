Last update: 2026-12-12 21:10 PT. Fixes for #1031 (FZ-13) and #1032 (FZ-14) from the #951 public-ingress property test (PR #1047); the harness's two known-gap gates are now outright failures. Based on #1034 (`fuzz-public-ingress`).

## What changed

- `netd/ingress_identity.go` (new): `KeepIdentity(pr)`, beside
  `KeepForwarded`. `UnixUpstream`'s `httputil.ReverseProxy` deletes every
  header the client's `Connection` header names (RFC 7230 §6.1) before it
  calls `Rewrite`, after netd stamped `CF-Connecting-IP`, `x-tw-cf` and
  `x-tw-object`. `KeepIdentity` copies those three from `pr.In` (always
  netd's value: both listeners run `stripIdentityHeaders` first) back to
  `pr.Out`. The tailnet path shares the proxy and stamps only the cf blob
  and the object ID; a header netd did not set stays absent.
  `netd/ingress.go`: one call in the `Rewrite` (#1031).
- `netd/public_serve.go`: `isUpgrade` is the RFC 7230 §6.7 test the proxy
  (`httputil`'s `upgradeType`) and the upstream apply:
  `httpguts.HeaderValuesContainsToken(Connection, "Upgrade") && Upgrade != ""`.
  An `Upgrade:` header alone, a `Connection: upgrade` token alone, or a
  token padded with U+00A0 is a plain request: it gets the request
  `Timeout` on an Upgrade route and passes off one (#1032).
- `netd/public.go`: the CONTRACT's step 2 states the upgrade test; step 5
  states that the proxy's hop-by-hop removal is followed by `KeepForwarded`
  and `KeepIdentity`, so the upstream always gets steps 3 and 4's values.
- `docs/public-ingress.md`: one sentence on what counts as an upgrade.
- `netd/public_props_test.go`: the `connection-token-deletes-stamped` and
  `upgrade-decision` gates are gone; the three `gaps.note` calls are
  `fail` calls (the FZ-13 one says when the client's Connection header
  named the missing header). `propGaps` keeps only the observation counter
  (`TW_FUZZ_STRICT` had nothing left to gate here), the regression cases
  stay as the pins. The header comment and the regression-case comments
  say the two findings are fixed.
- `security/LEDGER.md`: rows `H-conn-token-stamped` and `H-upgrade-decision`
  are **fixed**; `security/audit-2026-12/fuzzing.md` §4: FZ-13 and FZ-14
  say fixed in #1047 (both edited once the PR number was known).
- `changes/fix-public-ingress-headers.md` (kind `security`, `upgrade: []`).

## Commands run

- `go test -race -count=1 ./netd/ -run '^TestPublicIngressProps$' -v`:

  ```
  === RUN   TestPublicIngressProps
      public_props_test.go:705: seed 951, 400 random cases after 17 regression cases (TW_PROP_SEED overrides the seed)
      public_props_test.go:250: observed trailer-name-without-value: 34 case(s)
  --- PASS: TestPublicIngressProps (0.62s)
  PASS
  ok  	github.com/rosskukulinski/tailworks/netd	1.942s
  ```

  (34 trailer-name observations, up from 20: the cases the two gates used
  to catch now reach the upstream and are counted too.)
- `TW_FUZZ_STRICT=1 go test -race -count=1 ./netd/ -run '^TestPublicIngressProps$'`:
  `ok  	github.com/rosskukulinski/tailworks/netd	1.835s` (the variable
  no longer changes anything in this harness).
- Negative check: with the `KeepIdentity(pr)` call deleted from
  `UnixUpstream`'s `Rewrite`, `go test -count=1 ./netd/ -run
  '^TestPublicIngressProps$'` fails on exactly the FZ-13 regression cases
  (`conn-names-cf`, `ws-conn-names-cf`, `conn-names-object`,
  `conn-names-client-ip`), each with
  `the ingress's <header> is missing at the upstream (the client's Connection header named it and the proxy deleted netd's value; FZ-13)`,
  `FAIL	github.com/rosskukulinski/tailworks/netd	1.077s`. Call restored.
- Two more seeds, `TW_PROP_SEED=1` and `TW_PROP_SEED=2026`:
  `ok  	github.com/rosskukulinski/tailworks/netd	0.867s`,
  `ok  	github.com/rosskukulinski/tailworks/netd	0.815s`.
- `go test -race -count=1 ./netd/ -run 'Prop|Public|Upstream|Upgrade' -v`:
  20 PASS, among them `TestPublicUpgrade (0.56s)`,
  `TestPublicUpgradeLifetime (1.45s)`, `TestPublicIngressProps (0.62s)`,
  `TestPublicTimeout (1.31s)`, `TestUnixUpstreamLateBodyRead (0.14s)`.
  2 FAIL at 0.00s, `TestUnixUpstreamEarlyAnswer` and
  `TestWorkerdKeepsIdleConnLongerThanUpstream`, both
  `workerd not found at <repo>/node_modules/.bin/workerd: run npm ci at the repo root (make deps)`
  (a fresh worktree without `node_modules`). Rerun with `TW_WORKERD`
  pointing at a checkout's pinned workerd:

  ```
  --- PASS: TestUnixUpstreamEarlyAnswer (2.23s)
  --- PASS: TestWorkerdKeepsIdleConnLongerThanUpstream (12.22s)
  ok  	github.com/rosskukulinski/tailworks/netd	12.401s
  ```

- `go test -count=1 ./netd/... ./hostd/ -run 'Public|Ingress|Upgrade|WebSocket|Forward'`:

  ```
  ok  	github.com/rosskukulinski/tailworks/netd	14.975s
  ok  	github.com/rosskukulinski/tailworks/netd/nettest	0.268s [no tests to run]
  ok  	github.com/rosskukulinski/tailworks/netd/publicip	0.126s [no tests to run]
  ok  	github.com/rosskukulinski/tailworks/netd/sbxnet	0.156s [no tests to run]
  ok  	github.com/rosskukulinski/tailworks/hostd	0.549s
  ```

- `make lint`: ok, exit 0 (last targets `check-secrets-test: ok (11 fixtures)`, `check-secrets: ok`).
- `make changes-check`: `check-changes: ok (no upgrade-relevant paths changed)`.
- `gofmt -l netd/`, `go vet ./netd/`: clean.

## Left out

- `make e2e-public` (needs credentials and a real tailnet).
- The full `make test` (shared, loaded machine; CI runs it on the PR).
- hostd's side is read, not run: with `x-tw-cf` and `x-tw-object` kept,
  hostd's `ingressHandler` no longer answers `no_identity` /
  `unknown_object` to a request whose `Connection` header named them; the
  property test's recorder stands in for it.
