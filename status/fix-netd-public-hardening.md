Last update: 2026-12-12 19:05 PT. Audit fixes #883 (public error bodies) and #884 (SSRF guard follows the host's addresses); PR open.

# fix-netd-public-hardening

Two Low findings of the December 2026 security audit, workstream
`security-dataplane` (tracking #855): SD-01 (#883) and SD-02 (#884). Ledger
rows `H-public-error-detail` and `H-hostips-snapshot` in `security/LEDGER.md`
are now **fixed**, pinned by the tests below.

## #883: public error bodies leak the install path and workload name

A Funnel client whose request met a platform error got the error's full
`detail`: `UnixUpstream`'s dial error names the ingress socket path under
the state directory (on macOS that is `/Users/<login>/...`), hostd's
ingress handler names the workload ("workload X has no running instance",
the stall-fence reason). netd's `pubWriter` replaced only its own errors.

Fix (`netd/public_upstream_err.go`, hooks in `netd/public_serve.go`): on the
public path, an upstream response with a 5xx status and a `tw-error` header
(a platform error, whoever produced it) is swallowed and answered with a
fixed `503 upstream_unavailable` body whose detail names nothing on the
host; the upstream's headers go with its body (its `Content-Length` would
not fit ours). The request record keeps the upstream's code for the audit.
The withheld detail goes to the host log at Warn, one line per public node
per 10 s for the same error (a different one logs at once), with the count
of the lines it stands for. A tenant Worker's own 5xx (no `tw-error`)
passes through unchanged; tailnet callers are untouched.

Why a netd-side filter rather than fixed details in hostd: it covers every
upstream (hostd's handler, `UnixUpstream`, anything later) at one point,
needs no `publicBlob` checks spread over hostd, and leaves the operator's
detail where it was for tailnet callers and the log.

## #884: SSRF guard reads the host's addresses once

`RefreshHostIPs` ran once in `netd.New`; `classify` (tailnet egress) and
`internetBlocked` (Worker internet egress) checked that snapshot, and
`sbxnet` (container internet egress) copied `Config.HostAddrs` once per
proxy. An address acquired after start (IPv6 temporary address, DHCP
renewal, a VPN) was dialable until restart.

Fix:

- `netd/hostips.go`: `RefreshHostIPs` moves here and reads
  `Config.HostInterfaceAddrs` (new; nil: the OS via
  `publicip.InterfaceAddrs`). `startHostIPsRefresh` (one call in `New`)
  refreshes now, every `HostIPsRefreshEvery` (30 s) and on each change a
  `netmon` link monitor reports; both stop with the registry's context.
  With an injected source there is nothing of the OS to monitor, so only
  the ticker runs (that is what lets the test run under synctest).
- `netd/sbxnet`: `Config.HostAddrs` is now `func() []netip.Addr`, asked on
  every check (nil: `publicip.InterfaceAddrs`, read on each check); no more
  per-proxy snapshot. `hostd/containers.go` wraps a configured fixed list.
- `publicip.InterfaceAddrs` (new) is the one reader of the OS list.
- The translated-range rows the issue asks for in `publicip.TestBlocked`
  (IPv4-mapped, `::/96`, NAT64, 6to4, Teredo) were already there (landed
  with #921/#930, commit 24260fa4); nothing to add.

## Tests

Regression tests, written first and seen failing on the pre-fix code:

- `netd.TestPublicUpstreamErrorIsGeneric` (new file
  `netd/public_upstream_err_test.go`): a public node whose upstream is
  `UnixUpstream` of a missing socket under `.../Users/operator/state/...`;
  then a hostd-shaped `writeAPIError` body naming a workload; then a tenant
  500. Pre-fix: `detail "upstream: dial unix /tmp/.../Users/operator/state/
  run/h/i7-deadbeef/ingress.sock: connect: no such file or directory" has a
  path`. Asserts: 503 `upstream_unavailable`, detail without `/`, body free
  of `dial unix`, `ingress.sock`, the state dir, the login and the workload
  name, upstream headers dropped, the socket path in the host log, the
  record's code, the HTML form, and the tenant 500 passing through.
- `hostd.TestPublicIngress/NoInstanceDetail` (step 8 of the existing suite,
  `FenceAfter` 5 s): a 10 s late heartbeat (`fakemgmt.DelayHeartbeat`)
  leaves the lease stale, so the stall fence refuses with a detail naming
  the workload; the Funnel client's body has no `pubprobe`, no `heartbeat`,
  no data dir; the tailnet caller's 503 still says `workload pubprobe`.
  (A first version cut heartbeats instead; the self-fence undeploys the
  workload and closes the listener, so there is no body to check.)
- `netd.TestHostIPsRefresh` (`netd/hostips_internal_test.go`, synctest): an
  injected address source; both `internetBlocked` and `classify` allow an
  address, it appears, nothing changes at 30 s − 1 ms, both refuse it once
  the ticker fires, and after `Close` the set is frozen (synctest would
  also report a goroutine that outlived the bubble). Pre-fix: `after the
  ticker: internetBlocked(203.0.113.9) = "", want an address of this host`.
- `sbxnet.TestHostAddrsRefresh` (`netd/sbxnet/hostaddrs_test.go`): a flow
  to an allowlisted name passes, the host acquires that address, `blocked`
  refuses it, the next flow is reset at dial with a `forbidden_destination`
  audit saying so, and nothing was dialled for it. Pre-fix (func-typed
  `HostAddrs` still copied once in `New`): `after: blocked(203.0.113.7) =
  "", want an address of this host`.

Commands and results (this worktree, 2026-12-12; workerd from the main
checkout via `TW_WORKERD`):

```
go test -count=1 -race -run 'TestHostIPsRefresh$|TestPublicUpstreamErrorIsGeneric$' ./netd/   # ok 1.921s
go test -count=1 -race -run 'TestHostAddrsRefresh$|TestBlockedRanges$|TestDenyAllByDefault$|TestInternetAllowlist$' ./netd/sbxnet/   # ok 1.272s
go test -count=1 ./netd/...
    ok  github.com/rosskukulinski/tailworks/netd           107.561s
    ok  github.com/rosskukulinski/tailworks/netd/nettest   2.357s
    ok  github.com/rosskukulinski/tailworks/netd/publicip  0.120s
    ok  github.com/rosskukulinski/tailworks/netd/sbxnet    0.248s
go test -count=1 -run 'TestPublicIngress$' ./hostd/        # ok 11.512s
go test -count=1 -v -run 'TestPublicIngress$' ./hostd/     # === RUN TestPublicIngress/NoInstanceDetail; --- PASS: TestPublicIngress (10.66s)
make lint   # exit 0: check-changes ok (no upgrade-relevant paths changed), gofmt, go vet, staticcheck, govulncheck, tagged vets, check-secrets ok
```

Not run: the full `make test` (CI runs it on the PR; eight other branches
were building on this machine), `make e2e-public` (needs a real tailnet)
and `make e2e-container` (Docker; the sbxnet change is covered by its unit
tests and `TestHostAddrsRefresh`).

## Gaps and notes

- The link monitor is one `netmon.Monitor` (and its eventbus) per
  `Registry`, closed with it; each tsnet node already runs one, so the cost
  is a rounding error. A monitor that fails to start logs a Warn and leaves
  the 30 s ticker to refresh.
- `hostd.ContainerInternet.HostAddrs` stays a fixed list (a test hook; nil
  in production); when set it still replaces, not extends, the interface
  list for containers, as before.
- The withheld-error log line is per public node, not per workload; a
  workload with several public nodes logs once per node per window.
