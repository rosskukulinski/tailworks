Last update: 2026-12-12 PT. #951: property test for netd's public ingress (hop-by-hop, upgrade decision, identity headers, WebSocket path). Two Low findings filed (#1031 FZ-13, #1032 FZ-14), gated by `TW_FUZZ_STRICT`.

## What changed

- `netd/public_props_test.go` (new, package `netd_test`):
  `TestPublicIngressProps`. 17 hand-written regression cases, then 400
  seeded random header sets (`TW_PROP_SEED` overrides the seed), each sent
  as raw bytes on its own connection through the real path: the fake-Funnel
  public listener (`newPubEnv`), `servePublic`, `netd.UnixUpstream` (the
  `httputil.ReverseProxy` hostd sits behind) and a recording `http.Server`
  on a unix socket that stands in for hostd's ingress handler and completes
  an upgrade with a 101 plus one line through the tunnel. The generator
  covers identity headers in every spelling (lower, upper, canonical, mixed,
  `_`), duplicates, Connection token lists with ASCII and U+00A0 padding,
  every hop-by-hop header, `Upgrade` with and without the Connection token,
  chunked bodies with identity-named trailers (announced or not), a plain
  custom header as the positive control, four fake sources (one IPv6), and
  an Upgrade route (`/ws/*`) next to a plain one (`/plain/*`). 8 workers;
  0.6 s under `-race`.
- Oracles (what the recorder receives against what the ingress decided):
  1. Hop-by-hop: Connection, Keep-Alive, Proxy-Authenticate,
     Proxy-Authorization, Proxy-Connection, TE, Trailer, Transfer-Encoding,
     Upgrade, and every header a client Connection token names, are absent
     at the upstream on the plain path; an upgrade carries exactly
     `Connection: Upgrade` and the requested `Upgrade` value. `TE: trailers`
     is the one accepted exception (ReverseProxy forwards it on purpose, Go
     issue 21096). The custom header reaches the upstream unchanged unless
     a Connection token names it.
  2. Upgrade decision: off an Upgrade route, what `isUpgrade` calls an
     upgrade is refused 403 `upgrade_not_allowed` and never forwarded; the
     upstream sees an upgrade exactly when RFC 7230 token semantics
     (Connection token and Upgrade header, ASCII whitespace) say so, and
     never when netd admitted the request as plain; an upgrade completes
     with a 101 and the tunnelled line. `isUpgrade` says upgrade but the
     upstream saw a plain request: known gap `upgrade-decision` (FZ-14,
     #1032).
  3. Identity: `CF-Connecting-IP` and `X-Forwarded-For` equal the
     FunnelConn source (one value), `X-Forwarded-Proto` is `https`,
     `x-tw-object` is DeliverTo, `x-tw-cf` is one JSON blob with
     `requester.kind` public, the source IP, no `caller`, `objectId` =
     DeliverTo and none of the client's marker; every other header
     `isIdentityHeader` strips is absent; the client's marker appears in
     no identity header or trailer. A stamped header missing because a
     client Connection token named it: known gap
     `connection-token-deletes-stamped` (FZ-13, #1031); missing for any
     other reason fails outright.

  Known gaps are logged by default and fail under `TW_FUZZ_STRICT=1`; their
  inputs are the regression cases, so they stay visible until fixed.
- `netd/export_test.go`: `IsUpgrade` and `IsIdentityHeader` exported for
  the test.
- `security/audit-2026-12/fuzzing.md`: FZ-13 and FZ-14 in §4, the trailer
  and `TE: trailers` observations, row 21 names the harness, summary line.
- `security/LEDGER.md`: rows `H-conn-token-stamped` (#1031) and
  `H-upgrade-decision` (#1032), open.

## Findings

- FZ-13 (Low, #1031): a client `Connection:` token naming `x-tw-cf`,
  `x-tw-object` or `CF-Connecting-IP` makes the reverse proxy delete netd's
  stamped header (the RFC 7230 §6.1 removal runs after netd's stamping, and
  `KeepForwarded` restores only `X-Forwarded-*`). hostd refuses the first
  two (`no_identity`, `unknown_object`); the third goes missing for the
  workload. 85 of 417 cases. Fix proposed: a `KeepIdentity` beside
  `KeepForwarded` in `UnixUpstream`'s Rewrite.
- FZ-14 (Low, #1032): `isUpgrade` accepts an `Upgrade:` header or a
  `Connection: upgrade` token alone, and Unicode-trims the token; the proxy
  and the upstream need both (ASCII OWS). On an Upgrade route such a plain
  request skips the request Timeout (UpgradeLifetime only); off one it is
  refused 403. 129 of 417 cases. Fix proposed: `httpguts.
  HeaderValuesContainsToken(Connection, "Upgrade") && Upgrade != ""`, and
  the CONTRACT line in `netd/public.go`.
- Not findings: an announced trailer name reaches the upstream without the
  client's value (20 cases; the proxy clones `req.Trailer` before the body
  is read); `TE: trailers` is forwarded by design. No case put a client
  value into an identity header or trailer, no hop-by-hop header reached
  the upstream on the plain path, and no upgrade reached the upstream that
  netd had admitted as plain.

## Commands run

- `go test -race -count=1 ./netd/ -run '^TestPublicIngressProps$' -v`:

  ```
  public_props_test.go:723: seed 951, 400 random cases after 17 regression cases (TW_PROP_SEED overrides the seed)
  public_props_test.go:266: known gap connection-token-deletes-stamped: 85 case(s), e.g. conn-names-object: the client's Connection header named X-Tw-Object and the proxy deleted netd's value before the upstream (TW_FUZZ_STRICT=1 fails on it)
  public_props_test.go:266: known gap upgrade-decision: 129 case(s), e.g. upgrade-no-connection-plain: refused upgrade_not_allowed, but by RFC 7230 the request is not an upgrade (the proxy would have forwarded it as plain) (TW_FUZZ_STRICT=1 fails on it)
  public_props_test.go:269: observed trailer-name-without-value: 20 case(s)
  --- PASS: TestPublicIngressProps (0.61s)
  PASS
  ok  	github.com/rosskukulinski/tailworks/netd	1.941s
  ```

- `TW_FUZZ_STRICT=1 go test -race -count=1 ./netd/ -run '^TestPublicIngressProps$'`:
  `FAIL` on the 214 known-gap cases (85 + 129) and nothing else:

  ```
  public_props_test.go:269: observed trailer-name-without-value: 20 case(s)
  FAIL
  FAIL	github.com/rosskukulinski/tailworks/netd	0.914s
  ```

- `go test -count=1 ./netd/ -run 'Prop|Public' -v`: all 19 tests pass
  (`TestPublicIngressProps` 0.73 s on a loaded machine), `ok ... 24.344s`.
- `make lint`: ok (last target `check-secrets: ok`).
- `make changes-check`: `check-changes: ok (no upgrade-relevant paths changed)`.
- `gofmt -l netd/`, `go vet ./netd/`: clean.

## Left out

- `make e2e-public` (needs credentials and a real tailnet).
- The WebSocket framing itself: the upgrade path is exercised through the
  real proxy up to the 101 and one tunnelled line, which is where the
  ingress's work ends.
- hostd's side of the socket: the recorder stands in for `ingressHandler`;
  what hostd does with the headers it receives (`unknown_object`,
  `no_identity`) is read from `hostd/http.go`, not run.
- No production code changed: the two findings are issues with the fix
  spelled out, per the fuzzing programme's convention (strict gate and
  regression inputs until fixed).
- The full `make test` (shared, loaded machine; CI runs it on the PR).
