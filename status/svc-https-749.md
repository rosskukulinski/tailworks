Last update: 2026-12-10 PT. Issue #749: tailnet.https for Tailscale Services (svc:<name> on :443, TLS terminated by tailworks).

# svc-https-749

## Step 0: feasibility (done first, on a real tailnet)

Question: can the tsnet node that hosts a Service get the certificate for
the Service's FQDN from its own LocalAPI, and terminate TLS on the VIP's
`:443` itself, while tssvc keeps intercepting the VIP (empty serve-config
handler, no serve TLS)?

**Yes.** How it was checked:

- Code read (tailscale.com pinned at 5030108): `LocalClient.GetCertificate`
  / `CertPair` → LocalAPI `/cert/<domain>` → `LocalBackend.GetCertPEM` →
  `feature/acme` `resolveCertDomain`, which accepts any name in the netmap's
  `DNS.CertDomains`. Serve's own HTTPS handler for a Service
  (`getTLSServeCertForPort`) calls the very same `GetCertPEM` with the
  Service FQDN, so whatever serve can get, the LocalAPI hands to tailworks.
- Real tailnet (`tail7906d5`): `internal/tssvc/real_https_test.go`
  (`TestRealServiceHTTPS`, now part of `make e2e-svc`). Two ephemeral
  tagged tsnet nodes; Service `svc:ttest-tssvc` defined with `tcp:80` and
  `tcp:443`; the host advertises it via `tssvc.Host` (empty handlers on 80
  and 443) and terminates TLS in process with `lc.GetCertificate`. Result
  (2026-12-10):
  - the host's `CertDomains` listed `ttest-tssvc.tail7906d5.ts.net` 2 s
    after the advertisement;
  - `CertPair` for it took 35 s (first issuance);
  - `https://ttest-tssvc.tail7906d5.ts.net/` from the other node, verified
    against the public roots, answered 37 s after advertise, and WhoIs
    (`tssvc.WhoIs`) on the connection named the client node, src its real
    tailnet address.
  - The test added the grant `tag:ttest → svc:ttest-tssvc tcp:443` to the
    tailnet 1 policy (policy.ApplyRetry: additive, validated, If-Match;
    previous copy saved next to the API key file).

## What's built

- `internal/tssvc`: `Advertise` intercepts exactly the ports given; called
  again with fewer, it drops the others from the serve config.
- `netd/servicehttps.go`: each ready node routes Service flows on `:443` to
  a TLS server (serveIngress's handler, so WhoIs scoped to the VIP,
  `X-Forwarded-Proto: https`). `AdvertiseServiceWith(..., ServiceOptions{HTTPS})`
  gets the certificate source for the Service FQDN from the same
  `HTTPSCertFunc` as `tailnet.https` (fails with `tailnet_https_unavailable`
  before advertising anything), advertises 80+443, prefetches the
  certificate. SNI picks the certificate; unknown names fail the handshake.
  Withdraw drops the name and keep-alives; teardown closes the server.
- `hostd/service.go`: the advertisement carries `:443` while the workload's
  `tailnet.https` is on (`w.httpsOn`); a change re-advertises in place (the
  Service stays up on `:80`). Same health/withdraw rules as `:80`. Status
  `Service.https`.
- `mgmt`: `ServicePorts(https)`; `ensureService` lists `tcp:443` exactly
  while https is on and keeps other ports an admin added (the old
  "hand over a Service with tcp:443" test now uses tcp:8443). Placement
  needs the new host feature `service-https` for a Service + https
  workload (also on drain dry-runs). Preflight: the caps lint's suggested
  grant names both ports, and a new warning for a caller granted the
  Service on `tcp:80` but not `tcp:443`.
- CLI: `tw deploy` prints `✓ service svc:<name> · https://…/` with https;
  the svc caller grant printed by `tw deploy` / `tw policy` covers both
  ports.
- Docs: `docs/services.md` "HTTPS on the Service name" (incl. per-host
  certificate requests and renewal for replicas), `docs/tailworks-jsonc.md`
  `tailnet.https` drops the "Service stays http://" exception.
- `e2e/svc` (E2E-SVC) now deploys with `"https": true` and checks the
  definition has `tcp:443` and an `https://` call through the VIP's `:443`
  with the caller's identity. Tailnet 1's grant `tag:ttest →
  svc:ttest-svc-hello, tag:tw-wl-svc` got `tcp:443` added by hand
  (validated, If-Match; backup `tailnet1_acl.pre-749-svc-hello-443.hujson`).

- `netd/certprefetch.go`: a prefetch attempt now gets 10 minutes instead
  of 3. tailscaled cancels the ACME order with the request's context, and a
  Service name's first certificate took 4 minutes in one run, so a 3-minute
  attempt could never finish.

## Tests (2026-12-10, after merging origin/master incl. #754)

- `make lint`: pass. `make test`: pass (local; mbp unreachable).
- Hermetic, also with `-race`: `netd` `TestServiceHTTPS`,
  `TestServiceHTTPSUnavailable` (TLS on the VIP's :443 with the Service
  certificate, real caller, `X-Forwarded-Proto: https`, wrong SNI refused,
  https off keeps :80, withdraw closes both); `hostd`
  `TestWorkloadServiceHTTPS` (Worker sees `https://` `request.url` and the
  caller through the VIP; redeploy without https closes :443; redeploy
  without the Service withdraws both); `internal/tssvc` `TestHostPorts`;
  `mgmt` `TestServiceHTTPSDeploy` / `TestServiceHTTPSPreflight` /
  `TestServiceHTTPSWarnings` / `TestServiceDefPorts`; `cmd/tw`
  `TestServiceCallerGrant`; `internal/features`.
- Real tailnet, `TestRealServiceHTTPS` (`internal/tssvc`, tailnet 1):
  **pass** twice (certificate 35 s and 3m58s; caller preserved).
  `TestRealService`: pass.
- Real tailnet, E2E-SVC (`e2e/svc` `TestE2EService` with `"https": true`):
  **not passing here, blocked by Let's Encrypt.** The http:// part passes
  (VIP, caller identity); the https:// call timed out in two runs because no
  certificate was issued, the workload node's own `tailnet.https`
  certificate included (an existing feature). A later `TestRealServiceHTTPS`
  run logged the cause: `acme.Register: 429 ... too many new registrations
  (10) from this IP address in the last 3h0m0s` (every fresh tsnet node
  registers an ACME account; this machine had used them up). Needs a rerun
  of `make e2e-svc` from a machine/IP that isn't rate limited.
- `e2e-placement`: not run (replica placement unchanged; per-host
  certificate behaviour is documented, not new code).
