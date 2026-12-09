# doctor-probe-all-addrs

Found by the v0.6.0 release rehearsal (run 48377371935, `tailnet` /
`e2e-public`). `tw doctor`'s public probe dialed only `addrs[0]` of the public
DNS answer. That was the Funnel name's IPv6 address, which GitHub's runners
(IPv4-only) can't reach, so the probe failed. `dialTLSAny` now tries each
address in DNS order. `TestDialTLSAnyFallsBack` covers it, with `::1` (refuses
or unreachable) before 127.0.0.1.

`e2e/public` also reads `tw doctor --json` while it polls for the probe,
because doctor exits 1 when a check fails mid-wait.

## Tests
- `go test ./cmd/tw -run TestDialTLSAnyFallsBack`: pass.
- `go vet -tags e2epublic ./e2e/public/`: ok.
- `make lint test`: see the PR.
- `e2e-public` needs the release environment: a master rehearsal of `tailnet`
  runs it after this lands.
