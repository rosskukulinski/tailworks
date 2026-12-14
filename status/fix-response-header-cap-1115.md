Last update: 2026-12-13 19:05 PT. hostd's four proxies of a tenant app's answers read at most 1 MiB of an answer's headers (`netd.UpstreamHeaderMax`); over it the caller gets the documented 503 `upstream_unavailable` (#1115).

# fix-response-header-cap-1115

Issue #1115, option 1 (the maintainer's choice), a follow-up found while
fixing #1107 (`status/fix-admin-answer-cap-1107.md`, "Found, not fixed").

## What was wrong

hostd passes a tenant app's answers to its callers through four proxies:
`netd.UnixUpstream` (workerd), the microVM agent's `ingressProxy`, the
Node ingress transport (`hostd/node.go`) and the container port proxy
(`servePort`, `getTcpPort(p).fetch()`). None set
`MaxResponseHeaderBytes`, so net/http read and held up to its 10 MiB
default of an answer's headers per request in flight. The tenant's code
writes those headers, and tailnet ingress doesn't bound the requests in
flight, so a tenant that called its own app in parallel could make hostd,
which serves every tenant on the host, hold 10 MiB per open request.

## What changed

- `netd/upstream_headers.go` (new): `UpstreamHeaderMax = 1 << 20`, the one
  place the cap lives, the size of the request-header limit on an object's
  tailnet ingress. `UpstreamHeadersOver(err)` recognises net/http's error
  for an answer over the cap (net/http has no sentinel for it, only the
  text "server response headers exceeded"; the tests pin it).
- The four transports set `MaxResponseHeaderBytes: UpstreamHeaderMax`, each
  in its own comment-separated line so the aligned fields above don't move:
  `netd/ingress.go` (UnixUpstream), `hostd/vm/agent.go` (ingressProxy),
  `hostd/containers.go` (servePort), and for Node `hostd/upstream_headers.go`
  (new): `nodeTransport`, which `startNodeInstance` now calls instead of
  building the transport inline, so the test uses the transport hostd
  uses. `inst.direct` is still `boundHeaders`' copy with #1112's 64 KiB;
  no admin, probe, cron or Firecracker cap changed.
- Over the cap, net/http stops reading at 1 MiB (status line included),
  closes the upstream connection, and the proxy's ErrorHandler answers
  `upstream_unavailable`; its detail ends with net/http's
  `server response headers exceeded 1048576 bytes; aborted`. A public
  (Funnel) client gets the fixed detail, as for any platform error. A 1xx
  interim answer is counted on its own (ReverseProxy passes each on, and
  net/http starts counting again): checked by hand with a 103 and a 200 of
  900 KiB each through UnixUpstream, both passed.
- The container port proxy answers `upstream_unavailable` for an answer
  over the cap; every other transport error there is still `not_listening`.
- `hostd/instadmin.go`: `boundHeaders`' comment no longer says the Node
  ingress passes headers unbounded. `TestAdminHeaderCap` now builds the
  Node ingress with `nodeTransport` and pads 512 KiB (over the 64 KiB
  `inst.direct` cap, under the 1 MiB ingress cap) instead of 1 MiB.
- Docs: `docs/limits.md` "Requests" row (source
  `netd/upstream_headers.go:UpstreamHeaderMax`); `docs/errors.md`
  `upstream_unavailable` When and Fix; `docs/containers.md` "getTcpPort"
  says what `fetch()` gets. `security/LEDGER.md`: row
  `H-app-answer-header-cap`, after `H-runtime-admin-answer-cap`.
- No `changes/` fragment: `make changes-check` says "ok (no
  upgrade-relevant paths changed)".

## Decisions (for review)

- **503, not 502.** The issue says "502 `upstream_unavailable`", but
  `upstream_unavailable` is 503 in `docs/errors.md`, in
  `netd.Error.Status()` and in hostd's `errStatus`, and every other
  upstream failure on these tiers answers 503. The cap uses the documented
  503 rather than giving one code two statuses; the tests take the status
  from `netd.Error.Status()`.
- **Container port: `upstream_unavailable`, not `not_listening`.** That
  proxy answered every transport error with `502 not_listening`, which the
  polyfill turns into Cloudflare's "the container is not listening", the
  string `@cloudflare/containers` reads as "the port isn't up yet". A
  container that answered with too many headers is listening, and the issue
  gives `upstream_unavailable` for all four, so `fetch()` now resolves to
  that 503 response (the polyfill passes on codes other than
  `not_listening` and `container_*`).

## Tests

Each tier through `netd/upstreamtest.CheckCap` (new test-helper package): a
fake app writes an answer head of an exact size (unix socket, TCP, or the
guest's userspace stack). A head of exactly 1 MiB reaches the caller whole;
1 MiB + 1 byte gets the documented `upstream_unavailable` (status,
`tw-error` and body code) with a detail naming the cap; the proxy closes
that upstream connection (30 s deadline, for a loaded machine only); the
next answer at the cap passes.

- `netd.TestUnixUpstreamHeaderCap`, `netd.TestUpstreamHeadersOver`
- `hostd/vm.TestIngressProxyHeaderCap` (`fakeGuest`'s gVisor guest stack,
  through `vnet.dialGuest`; darwin and linux)
- `hostd.TestNodeIngressHeaderCap` (`nodeTransport` + `nodeIngress`)
- `hostd.TestContainerPortHeaderCap` (`sandboxtest` backend, `servePort`)
- `hostd.TestAdminHeaderCap` (updated, see above)

Runs:

- Mutation check, before committing: with `MaxResponseHeaderBytes` removed
  from each transport in turn, each tier's test fails ("over the cap, a head
  of 1048577 bytes: 200 ... want 503 upstream_unavailable"); with the
  container ErrorHandler's new branch disabled, `TestContainerPortHeaderCap`
  fails with `502 not_listening`. Restored after.
- `go test -count=1 -run 'TestUnixUpstreamHeaderCap|TestUpstreamHeadersOver' ./netd/`,
  `-run TestIngressProxyHeaderCap ./hostd/vm/`,
  `-run 'TestNodeIngressHeaderCap|TestContainerPortHeaderCap|TestAdminHeaderCap|TestProbeDrainCap|TestAdminAnswerCap' ./hostd/`
  (macOS arm64): pass.
- Lima `twd-dev` (Linux arm64, Go 1.27.5), from `git archive` of the
  branch: `GOTOOLCHAIN=local go test -count=1 -run '...HeaderCap|TestUpstreamHeadersOver' ./netd/ ./hostd/vm/`
  and `-run 'TestNodeIngressHeaderCap|TestContainerPortHeaderCap|TestAdminHeaderCap' ./hostd/`: pass.
  None of the four tiers is Linux-only; this ran the same tests on CI's OS.
- `go vet` and `GOOS=linux go vet` of `./netd/ ./netd/upstreamtest/ ./hostd/ ./hostd/vm/`: clean.
- `make lint test` (macOS arm64, after merging `origin/master` at
  `befda447`, nothing new): exit 0. gofmt, vet (linux and darwin),
  staticcheck, govulncheck ("No vulnerabilities found."),
  check-secrets-test (11 fixtures), check-secrets, changes-check,
  api-check, compat-check: ok. `go test -race`: every package ok
  (`netd` 117.9 s, `hostd` 324.1 s, `hostd/vm` 6.8 s, `cmd/tw` 187.5 s,
  `docs`, `security/attacks`), `TestPanicIsolation` ok, `./e2e/...` ok;
  `npm test` and the node tests: pass.
- `make e2e-compat` (tailnet 1, macOS arm64 host): `--- PASS:
  TestE2ECompat (387.30s)`. Matrix: 85 PASS, 7 XFAIL (the expected
  failures COMPAT.md lists), no FAIL or XPASS. 1 skipped:
  `ag-mcp-worker-auth` needs Let's Encrypt certificates (`TW_TEST_ACME=1`,
  which the weekly `letsencrypt.yml` workflow sets; #1060).

Not run: the other suites in AGENTS.md's table don't cover these paths
(no mgmt, store, placement, workerd pin, templates or SDK change).

## Not done

- Requests in flight per workload on tailnet ingress are still not bounded
  (now 1 MiB of headers each). The issue calls that the larger lever and a
  separate decision.
