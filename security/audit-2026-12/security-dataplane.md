# Security audit: data plane and supply chain

Workstream `ws-security-dataplane` of the December 2026 run
([README](README.md)). Audited at master `ae6ab507` (2026-12-12), read-only,
hermetic (no tailnet, no keys, no `make test`). The classifier probe table in
section 2 was executed offline from a scratch module that imports
`netd/publicip` from this tree; everything else is a `file:line` trace.

Evidence standard: `security/LOOP.md` hard rule 6. CONFIRMED means an
executed test or an unambiguous `file:line` trace re-read before writing;
PLAUSIBLE means traced but not executable here. Severity uses the Pass 1
scale (`security/RED-TEAM.md:12`). Boundaries are `security/THREAT-MODEL.md`
B1 to B11.

**Disclosure gate:** 0 findings withheld. Nothing found is Critical, High on
B1, or cross-tenant exploitable. The private file
`/tmp/tw-audit-2026-12/security-dataplane-private.md` was not needed.

**Headline.** The identity pipeline and the egress guard hold on every path
(sections 1 and 2): every header tailworks writes is in a strip list pinned
by a test, every ingress path takes identity from WhoIs on the socket, and
the SSRF classifier refused every probe it should. The eight findings are
Low: one information leak to anonymous public clients (SD-01), one
boot-time snapshot in the SSRF guard (SD-02), a fail-open corner in
`install.sh` (SD-03), a missing host-side downgrade guard (SD-04), I5
coverage gaps in `tw` output (SD-05), and three supply-chain hygiene gaps
(SD-06 to SD-08).

## 1. Ingress identity pipeline

Headers tailworks itself writes (grep of `Header.Set`/`Header().Set` in Go,
and `headers.set` in `hostd/gen/js`): `x-tw-cf`, `x-tw-object`,
`tw-error`, `x-tw-exec`, `x-tw-exec-pid`, `Tw-Host-ID`, `Tw-Host-Token`,
`Tw-Error`, `Tw-Event`, `Tw-Actor`, `Tw-MCP-Tools`, `Tw-Version`,
`CF-Connecting-IP`, `X-Forwarded-For`, `X-Forwarded-Proto`,
`X-Forwarded-Host`, `x-tw-binding`, `x-tw-rpc`, `x-tw-asset-miss`,
`x-tw-class`, `x-tw-name`, `x-tw-ts`, `x-tw-nonce`, `x-tw-mac`, `x-tw-as`,
`x-tw-host`, `x-tw-caller`, `x-tw-local-token`, `traceparent`,
`Tailworks-Binding`.

The strip list (`netd/ingress.go:126` `isIdentityHeader`): prefixes
`x-tw-`, `tw-`, `cf-`, `x-forwarded-`, `x-poi`, `x_tw_`, `tw_`,
`tailscale-`; exact `tailnet-assertion`, `forwarded`, `x-real-ip`,
`true-client-ip`, `proxy-authorization`. Every identity header above falls
under `x-tw-`, `tw-`, `cf-` or `x-forwarded-`. Two headers pass by design
and have their own gate: `traceparent` (honoured only for tailnet callers,
`hostd/telemetry.go` `startIngress`; a public request starts a new trace)
and `Tailworks-Binding` (`hostd/servicebind.go:49`; the callee honours it
only from a caller whose cert says `caller.tw`, refuses public and object
nodes, `hostd/servicebind.go:203`; tenant copies are removed on egress at
`:66-67`, `hostd/node.go:464`, `hostd/gen/js/platform.js:598,635`; the
raw-socket residual is ledger H-binding-wire).

| Path | Listener and WhoIs | Strip | Blob and seal | Kill marker | Public `getCaller` | I9 | I3 |
|---|---|---|---|---|---|---|---|
| Tailnet node `:80` | `netd/ingress.go:163` WhoIs on `req.RemoteAddr` (5 s) | `:146` before anything is set | `:172-177` `CallerFromWhoIs`, `applyCert` (fail-closed `CapsWithheld`, `:65-79`), `x-tw-cf`, `x-tw-object`; hostd seals at `hostd/http.go:117` (`hostd/sealcf.go:16`), ticket at `:116` | `netd/ingress.go:157` refuses killed/closed before upstream; in-isolate `killGate` `hostd/gen/js/tw-rt.js:1481` | n/a | holds | holds |
| Tailnet node `:443` (`tailnet.https`) | same handler, `netd/tailnethttps.go:11,199` TLS 1.2+ | same | `markTLS` after the strip (`:262-264`) | same | n/a | holds | holds |
| Tailscale Service `:443` | same handler, `netd/servicehttps.go:17-19,63` | same | same | same | n/a | holds | holds |
| Public (Funnel) | `netd/public_serve.go` Funnel-only conns (`TestPublicNonFunnelConnClosed`); no WhoIs | client copies stripped, then `CF-Connecting-IP`, `X-Forwarded-For`, `X-Forwarded-Proto` set (`:667-669`) | blob has `requester{kind:public,ip,port,proto,host}` and no caller (`:673-677`); hostd adds no seal and no ticket (`hostd/http.go:116-117` run only for non-public) | netd `:157`; `publicEnv` refuses creates (`tw-rt.js:1691`) | `js/packages/tailnet/src/caller.ts:64-65` throws `public_request`; `isPublic` keys off `requester.kind` (`platform.js:34`) | holds | holds |
| Same-host hop | in-process, `netd/samehost.go:185-202`: refuses public nodes, port must be the ingress port, destination packet filter `CheckTCP` | goes through `serveIngress` | same | same | n/a | holds | holds |
| Service binding (ADR-053) | the callee's tailnet path above | same (`Tailworks-Binding` deliberately kept) | `bindingIngress` `hostd/servicebind.go:203`: needs `caller.tw`, refuses public and object nodes, entrypoint/method validated `:193` | same | n/a | holds | holds |
| Egress CONNECT tunnel | `hostd/connect.go:132-177`: hijack, preamble within 10 s, `ConnectTokenOK` loopback token (`:159`), facet/workload auth, 256 sockets per object (`:33`), `DialEgress` | no HTTP headers cross; attribution from preamble + MAC | n/a | kill resets flows (`netd/kill.go`) | n/a | n/a | holds |
| Node tier | `hostd/node.go:376`: refuses a blob with no caller (`:405-406`, so public requests never reach a Node app); strips `x-tw-*`/`tw-*` again (`:418`); signs `x-tw-caller` with per-start key, nonce, iat (`:442`); proxy Basic auth constant-time (`:455`) | yes | `@tailworks/node` verifies HMAC, skew, nonce replay (`js/packages/node/src/index.ts:106-140`) | n/a | n/a | holds | holds |

Seal points: `hostd/sealcf.go:16` (hostd), `platform.js:551-559`
(`verifiedCaller`, exp bounded to 6 min ahead), `tw-rt.js:846-880`
(`unseal` via the platform verify oracle, cache 1024). The documented gap
(`docs/security-model.md:509-522`, seal replay inside a workload) stands;
nothing new.

Verdict: I9 and I3 hold on every path. Pinned by
`netd:TestStripIdentityHeadersPrefixes`, `netd:TestChain/ForgedIngressHeadersStripped`,
`hostd:TestHostd/ForgedHeadersStripped`, `hostd:TestStripRoutingHeaders`,
`netd:TestPublicHeadersAndBlob`, `hostd:TestPublicIngress`,
`hostd:TestServiceBindings`, `security/attacks:TestRT05_EgressMACReplayRefused`.

## 2. SSRF and egress guard

Pipeline (HTTP egress and CONNECT alike): `netd/egress.go:194`
`resolveEgress` (refuses `%` zone ids `:222`, empty host, bad port; a
non-tailnet IP literal and any name not in the netmap go to the internet
path) → `netd/internet.go:80` `internetRoute` (`publicip.SpecialName` on
names before any lookup `:97-98`, `internetBlocked` on literals `:93-95`,
per-object policy, port policy) → `dialInternet` `:144`: resolve, refuse
the whole name if **any** answer is forbidden (`:167-170`), dial one of the
checked addresses (`:173-175`, no second lookup, so no rebinding window).
`internetBlocked` (`:115`) = `publicip.Blocked` + `r.hostIPs` +
`Internet.HostAddrs` + `ExtraForbidden`. Containers: `netd/sbxnet/sbxnet.go:340-375,687-696`
apply the same rules to the guest's synthetic-address flows.

Probe table, executed offline against `publicip.Blocked` at `ae6ab507`
(`/tmp/tw-audit-2026-12/probe/main.go`):

| Input | Result | Note |
|---|---|---|
| `127.0.0.1`, `127.1.2.3`, `::1` | refused (loopback) | |
| `0.0.0.0`, `::` | refused (unspecified) | |
| `0.1.2.3` | refused (`0.0.0.0/8`) | |
| `10/8`, `172.16/12`, `192.168/16`, `fc00::/7` incl. `fd7a:115c:a1e0::/48` | refused (private) | |
| `169.254.169.254`, `169.254.1.1`, `fe80::1` | refused (link-local) | metadata services |
| `100.64.0.1`, `100.100.100.100`, `100.127.255.255` | refused (`100.64.0.0/10`) | tailnet CGNAT |
| `192.0.0.1`, `192.0.0.170` | refused (`192.0.0.0/24`) | |
| `198.18.0.1` | refused (`198.18.0.0/15`) | |
| `224.0.0.1`, `239.255.255.250`, `ff02::1`, `ff0e::1` | refused (multicast) | |
| `240.0.0.1`, `255.255.255.255` | refused | |
| `::ffff:127.0.0.1`, `::ffff:10.0.0.1`, `::ffff:169.254.169.254` | refused after `Unmap()` | IPv4-mapped (`publicip.go:39`, `internet.go:116`, `sbxnet.go:688`) |
| `::7f00:1` (IPv4-compatible) | refused (`::/96`) | |
| `64:ff9b::7f00:1`, `64:ff9b::a00:1`, `64:ff9b::808:808`, `64:ff9b:1::7f00:1` | refused (NAT64 well-known and local-use) | |
| `2002:7f00:1::`, `2002:a00:1::` | refused (6to4 `2002::/16`) | |
| `2001::1`, `2001:0:7f00:1::` | refused (Teredo `2001::/32`) | |
| `fec0::1`, `100::1` | refused | site-local, discard |
| `8.8.8.8`, `1.1.1.1`, `::ffff:8.8.8.8`, `2606:4700::1111` | allowed | |
| `192.0.2.1`, `198.51.100.1`, `203.0.113.1`, `2001:db8::1` | **allowed** | documentation ranges, unrouted; harmless |
| `192.88.99.1` | **allowed** | deprecated 6to4 relay anycast, unrouted |
| `2001:10::1`, `2001:20::1` | **allowed** | ORCHID, unrouted |
| `[fe80::1%en0]` | refused before the classifier (`egress.go:222`) | zone id |
| `localhost`, `LOCALHOST.`, `foo.local`, `foo.internal`, `foo.lan`, `foo.home`, `foo.corp`, `foo.onion`, `foo.test`, `foo.invalid`, `1.2.3.4.in-addr.arpa`, `metadata`, `metadata.google.internal`, `foo.0x7f`, `foo.1`, `foo.localdomain`, `foo.alt`, `foo.intranet` | refused by `SpecialName` | single label, special-use TLD, numeric or `0x` TLD |
| `example.com` | allowed | |
| port 25 | refused unless an allowlist entry names it (`publicip/ports.go`, `netd/internetports.go`, `sbxnet.go:360`) | 465/587 allowed |

Other forms:

- **Mixed DNS answers.** Refused as a whole (`internet.go:167-170`): one
  private AAAA poisons the name. CNAME chains resolve to addresses before
  the check, so a CNAME to a special suffix is covered by the address
  check, not the name check.
- **Redirects.** workerd follows redirects inside the isolate; each hop is
  a new egress request through `WorkloadEgress`/`Egress` and is classified
  again (`platform.js:596-640`). h2 coalescing does not apply: netd dials
  per request with the checked address and sets `Host` itself.
- **Happy Eyeballs.** `dialInternet` tries the checked addresses in order
  (`:173-175`); no address outside the checked list can be dialled.
- **Loopback of hostd/netd.** Loopback is refused outright; the host API
  is a unix socket (0600, `procsb.Guard`) and the loopback-mode servers
  need `x-tw-local-token` (`hostd/gen/gen.go:111,409`).
- **Host's own addresses.** Refused via `r.hostIPs` (`egress.go:323`,
  `internet.go:125`), read once at `netd.New` (`netd/registry.go:228`):
  finding SD-02.
- **Allowlist forms.** `*`, `*.suffix` (strictly under), exact names,
  IPs, CIDRs, each with optional `:port`; an IP literal matches only net
  entries (`publicip.go:89-170`). Fail closed.
- **Exit-node mode.** `hostd/exitnode.go`: resolution through the exit
  node (DoH to the peer API or DNS over TCP), fail closed; the same
  classifier runs on the answers.

Gaps: the documentation and ORCHID ranges and the deprecated 6to4 relay
prefix are not in `blockedNets`. All are unrouted on the internet and name
nothing on a host, so this is a completeness note, not a finding. NAT64
network-specific prefixes and 6rd prefixes are not knowable in advance; a
host behind NAT64 with an NSP should put it in `ExtraForbidden`
(`netd/registry.go` `Config.ExtraForbidden`); worth one line in
`docs/egress-modes.md` or `recipes.md`.

Pinned by `netd/publicip:TestBlocked`, `TestSpecialName`, `TestAllowlist`,
`netd:TestInternetEgress`, `hostd:TestWorkerInternetEgress`,
`hostd:TestTCPEgressInternet`, `hostd:TestTCPEgress/Refusals`,
`hostd:TestContainersEgress` (containers). The IPv4-mapped, NAT64, 6to4
and Teredo rows are not all named in `TestBlocked`; SD-02's issue draft
adds them to the table test.

## 3. Public ingress hardening

| Concern | Where | Verdict |
|---|---|---|
| Once-decoded path (#154, ledger H21) | `internal/publicspec.CanonicalPath` refuses `%2f`, `%5c`, backslash, non-clean paths, `/_tw`; `netd/public_serve.go:640-647` matches the canonical path; pinned by `internal/publicspec:TestCanonicalPath`, `netd:TestPublicRoutes` (and `FuzzCanonicalPath` from the fuzzing workstream, untracked at `ae6ab507`) (`/webhooks%2F..%2Fadmin` → 400) | holds |
| Control bytes (#185) | `CanonicalPath` refuses `<0x20` and `0x7f`; `validPattern` (`publicspec.go:252-273`) refuses `?#%\ \t` in route patterns; the fuzzing workstream's target (untracked at `ae6ab507`) asserts no control byte survives | holds |
| I6: one client can't close the listener | per-IP token bucket and `MaxConnsPerIP` (`/64` for v6), `maxIPBuckets=10000` with eviction (a flood of distinct IPs evicts arbitrary buckets, bounded by the per-node bucket); pinned by `TestPublicRateLimits`, `TestPublicMaxConns` | holds; eviction under an IP flood degrades per-IP fairness to the per-node limit, acceptable |
| I7: public names owned per tenant | mgmt (`public_name_owned`, `public_name_taken`); hostd refuses a create for a name another tenant owns; `docs/public-ingress.md:102-122`; mgmt tests (control-plane workstream) | holds (not re-traced here) |
| Slowloris and timeouts | first-request deadline (`netd/public_conns.go:84-125`), `ReadHeaderTimeout` 10 s, `IdleTimeout` 60 s (`public_serve.go:294-295`), upgrade lifetime bounded (`public_conns.go:169-174`); pinned by `TestPublicTimeout`, `TestPublicUpgrade` | holds |
| Body and header limits | `MaxHeaderBytes` (`:288-298`, re-checked at `:596-599` so the limit is netd's error, not Go's plain 431), `MaxBytesReader` body with `pubWriter` swapping output on overflow (`:480-530`); pinned by `TestPublicBodyLimits` | holds |
| WebSocket | upgrade only on listed `upgrade` routes (`:656`), lifetime bounded | holds |
| Request smuggling netd → workerd | Go `net/http` parses and re-frames; the reverse proxy sends a fresh request with its own framing to the unix socket; `Transfer-Encoding`/`Content-Length` conflicts are rejected by Go's server | holds (by construction) |
| Error page escaping | `netd/errors_html.go:66` `html/template`, `x-content-type-options: nosniff` (`:105`), no path or detail in the page (`docs/public-ingress.md:251`) | holds for netd's own errors |
| Response header injection | netd sets its headers with `Header.Set` on values it derived (IP, `https`), the blob is JSON-encoded (`:673-677`), so a client `Host` cannot break a header line | holds |
| Upstream error bodies to public clients | `pubWriter.writeErr` only replaces netd's own errors; a JSON error produced by hostd or the reverse proxy passes through with its `detail` | **SD-01** |

Tailnet ingress has no body limit or deadline (`netd/registry.go:589`,
`limits.md#tailnet-no-deadline`); the tailnet policy decides who may call,
so this is a documented availability trade-off, not a finding.

## 4. Platform wrapper vs hostile tenant code (B1)

- **`env.__TW`.** The tenant worker's `__TW` binding is the platform's
  `TailnetApi` entrypoint with `props {"kind":"workload"}`
  (`hostd/gen/gen.go:521`); user var names may not start with `__TW`
  (`:531`). `guardEnv` deletes it from the env tenant code sees
  (`tw-rt.js:1659-1663`), but class handlers keep the raw env on
  `this.__tw_raw` (`:1797`) for scoped imports, so tenant code can reach
  the stub. That gains nothing beyond `ctx.tailnet`: `TailnetApi` strips
  `actingFor`/`public` arguments and `attestedAs` (`platform.js:768-772`)
  takes the identity from props for object kind, and for workload kind
  accepts an `as` only for a non-facet class of the same workload, which is
  the documented plain-DO sharing (`docs/egress-modes.md:24`). Accurate.
- **Raw bindings.** Namespaces are wrapped by `guardNamespace` (admit per
  create, `public` mode refuses `newUniqueId` and id-addressed gets,
  `tw-rt.js:1627-1657`); stores by `wrapStores`. A plain DO shares the
  isolate with the Worker, so a tenant that rewrites built-ins defeats
  in-isolate checks: documented (`docs/security-model.md:518-520`), and
  facets get their own isolate. Nothing new.
- **Worker-loader / facet boundary.** `Host_<Class>` platform objects front
  facets: `hostAdmitted` → `hostEnsure`, `__killed` gate, `checkHostCap`
  for `__tw_kill`/`__tw_intercept`/`__tw_alarm_op` (`platform.js:357-400`).
  Out-of-isolate checks (hostd): MAC on every object egress
  (`hostd/gen/mac.go:56-92`, nonce cache `:94-120`, skew 2 min), ticket
  for creates (`:141-150`, TTL 2 min), `egressgate.go` holds egress until
  mgmt accepted the ready report.
- **#337 compat flags.** `checkCompatFlags` refuses experimental flags;
  pinned by `hostd/gen:TestExperimentalFlagsRefused`. Fixed.
- **Node tier egress proxy.** Basic auth `tw:<token>` compared constant
  time (`hostd/node.go:455`); token and `TW_CALLER_KEY` live in the
  process environment (`:207-209`), readable by any same-uid process the
  sandbox lets at `/proc` or `sysctl`: processes workstream.
- **kvwire / r2wire.** Key ≤ 512 B, metadata ≤ 1 KiB JSON, value ≤ 2 MiB
  minus header, list ≤ 1000, bulk ≤ 100 (`internal/kvwire/kvwire.go:36-113`);
  versioned entries refuse newer versions (`:73-86`,
  `internal/r2wire/refs.go:47,86`). R2 blob names are built by hostd from
  tenant, workload and bucket as hostd knows them plus a hostd-generated
  32-hex ID, every element checked (`hostd/r2/backend.go:63-73`); the FS
  backend joins under `Root` (`fs.go:19`). No traversal. Store API bodies
  ≤ 6 MiB and only declared stores (`hostd/stores.go:33,103-115`).
- **audit() flooding and forgery (RT-02, I4).** `TenantAuditRecord`
  rewrites kind to `tenant_note`, caps 4096 B and 64 notes per call
  (`hostd/http.go:250`), a per-object token bucket (10/s, burst 200,
  `hostd/auditlimit.go:20-24`) refuses before chaining, and host records
  spill to disk rather than drop (`hostd/audit.go:22-27`). Pinned by
  `security/attacks:TestRT02_AppAuditCannotForgeAuthorization`,
  `TestRT3_H03_AuditFloodKeepsHostRecordsAndChain`. Holds.
- **Telemetry ingestion.** `/v1/tail` and `/v1/spans` bodies ≤ 4 MiB
  (`hostd/telemetry.go:494-505`); an `as` naming a class the app does not
  have is dropped (`:510-512`); the platform slims events first
  (`TAIL_MAX_LOGS` 100, `TAIL_MAX_LINE` 4096). Only the platform worker
  reaches the host API (`globalOutbound="deny"`, `gen.go:478`). Holds.
- **Approvals.** `callerApprover` takes the approver from the WhoIs blob
  only, refuses `CapsWithheld` (`hostd/approvals.go:610-625`); Workflows
  refuse approval events from app code and drop `approver`
  (`platform.js` `WorkflowGate`). Holds.

## 5. Supply chain and release

| Item | Where | Verdict |
|---|---|---|
| Key pinning | one Ed25519 SSH key, namespace `tw-release`, in `internal/releasesig/allowed_signers`, copied into `install.sh` and `get.sh` between markers; `make test` fails on drift; `release.sh:70-71` verifies its own signature against the pinned file; `release-check.sh:46-47` refuses a release with no pinned key | holds |
| `SHA256SUMS` parsing | `install.sh:177-179` `sha256sum -c`; `get.sh:98` awk exact name match; `cmd/tw/upgrade.go:781-808` exact name, `*` prefix tolerated; `releasesig.VerifyTree` requires every listed file present and every regular file listed | holds |
| Verify-before-run ordering | `get.sh`: download → signature (`:84-96`, dies without `ssh-keygen` `:93`) → checksum → extract → `install.sh`. `tw upgrade`: download → same-origin checksum → hardened extract (`releasesig.ExtractTarGz`: `os.OpenRoot`, `O_EXCL`, symlink check, 1 GiB per file) → `verifyUpgradeRelease` (`cmd/tw/upgrade.go:430`, `upgradesig.go:40-62`) → `install.sh` (`:503`). hostd: download with ordered SHA-256 (`hostd/upgrade.go:148-178`) → extract → `verifyRelease` pinned keys (`:120-124`) → `VERSION == ordered` (`:128-131`) → `install.sh`. `install.sh` itself: signature → checksum → smoke-test binaries → swap, `.prev` kept | holds; one fail-open corner: **SD-03** |
| Downgrade protection | `tw upgrade` refuses when the release ≤ installed (`upgrade.go:461-465`); mgmt's fleet plan blocks downgrades (`mgmt/upgrades_test.go:154-157`); hostd checks only `VERSION == ordered` | **SD-04** |
| TOCTOU | staging dirs are fresh 0700 under the state dir (`upgrade.go:419-423`, `hostd/upgrade.go:102-106`); `install.sh` runs from the verified extraction; `--from <dir>` is verified in place by `VerifyTree` | holds |
| Pipe-to-shell | `get.sh` is `sh` without `curl \| sh` in the docs' primary path (INSTALL.md shows download then run); refuses root; same pinned key | acceptable |
| workerd binary provenance | `scripts/release.sh:119-127`: `npm pack @cloudflare/workerd-<os>-<arch>@<pin>`, sha512 compared to `package-lock.json`'s `integrity`, `check-arch.mjs`; the pin is `internal/version.WorkerdPin` = `package.json` = lockfile (`TestWorkerdPinMatchesLockfile`) | holds; trust root is npm's registry integrity, no upstream signature exists to check |
| Pyodide | `internal/pyodide`: per-bundle SHA-256 pins in `bundles.txt`, checked on download (`:136-148`), read-only to the sandbox | holds |
| OCI / registry | digests validated (`internal/oci/layout.go:149,286,295`), verifier on blob reads (`:201`), per-tenant namespaces, cross-tenant blob 404 (`internal/registry/registry.go:1-20`); sandbox images pushed by digest to immutable tags (`publish-sandbox-images.yml:54-86`), `make test-images` checks each pinned digest | holds |
| Guest pins | `guest/inputs.sh`: Ubuntu base, kernel 6.1.155, Firecracker 1.17.0, jailer, kernel config, CA deb, each with a SHA-256 and `fetch` deletes a mismatch | holds; manual (RELEASING.md says so) |
| Actions pinning and permissions | every `uses:` in all five workflows is SHA-pinned with a version comment (grep found none unpinned); top-level `permissions: contents: read` with job-level `contents: write` (release upload), `id-token: write` (npm), `packages: write` (images); no `pull_request_target`, `workflow_run` or `issue_comment` triggers; no `github.event.*` text in `run:` steps; the self-hosted `tw-release` runner runs only `release.yml` jobs (tag push and `workflow_dispatch`), CI runs on GitHub-hosted runners | holds |
| npm publishing | OIDC trusted publishing, no token, provenance attached (`npm-publish.yml:15-16,34-36`), npm pinned `11.21.2`, release event only | holds |
| Lockfile and install scripts | `package-lock.json`: 351 `sha512` integrity entries; `workerd` has an install script (places the platform binary), no other `preinstall`/`postinstall` | holds |
| Dependabot | github-actions, gomod (root, tools), npm (root, e2e/node, e2e/vitest); tailscale and workerd in their own groups | **SD-08**: `docker` ecosystem not configured for `guest/images/Dockerfile.debian-trixie-python` |
| `check-secrets.sh` | `tskey-*` shapes, real home directories, one private-workflow phrase, optional `.git/info/private-patterns` | **SD-07** |
| SBOM / SLSA | no `attest-build-provenance`, SBOM or SLSA step for tarballs or images (grep: one comment); npm packages get provenance | **SD-06** |

## 6. Rendering and logs (I5, redaction)

**`tw` output.** `cmd/tw/termsafe.go` gives every command `tsafe`/`tsafeAll`
(`internal/termsafe.String/Strings`); `--json` goes through `termsafe.JSON`
in `emit` and the NDJSON writers (`cmd/tw/main.go:298-306,380`,
`agentjson.go:95,157`, `logs_records.go:56-132`). Coverage by file, counted
as `tsafe(`/`tsafeAll(`/`termsafe.` calls against `fmt.Printf`-style
prints of fields that another principal may control:

| File | tsafe calls | raw prints | Strings from another principal |
|---|---|---|---|
| `ls.go` | 6 | 10 | covered (H13) |
| `status_view.go` | 7 | 15 | covered (H13) |
| `ops.go` (audit) | 8 | | covered (H13) |
| `logs_records.go` | 4 | | covered |
| `d1.go`, `kv.go`, `r2.go`, `queues.go` | 4, 2, 2, 3 | 17, 13, 10, 14 | row values covered; headers and counts are tw's own |
| `approve.go` | 3 | 5 | params covered |
| `public.go` | 0 | 9 | route patterns and public URL (`:135-139`): tenant's `tailworks.jsonc` |
| `exposenames.go` | 0 | 6 | public name and `ClaimedBy` (`:71`) |
| `images.go` | 0 | 5 | image ref, repository, `CreatedBy` (`:193,206`); refs are charset-limited by `oci.ParseRef` |
| `approvers.go` | 0 | 5 | policy snippet lines from the app's config (`:110`) |
| `telemetry.go` | 0 | 7 | OTLP endpoint and header names (`:134-138`): tenant-admin set |
| `tenant.go`, `host.go`, `store.go`, `secret.go` | 0, 1, 0, 1 | 11, 14, 3, 7 | tenant names, host names, store names, secret names: admin-created identifiers with validated charsets |

Verdict: the H13 fix covered `ls`, `status`, `audit`, `logs` and the data
commands. The commands added since (`public`, `expose`, `images`,
`approvers`, `telemetry`) print without `tsafe`; where their inputs are
validated identifiers that is harmless, but public route patterns are not
control-byte checked at declaration (`validPattern` refuses only
`?#%\ \t`, `internal/publicspec/publicspec.go:259`): **SD-05**.

**Admin UI.** `mgmt/ui` renders with `html/template` (`ui.go:27`); the one
`template.HTML` value is built from an `int64` timestamp (`views.go:349-354`);
`static/app.js` refreshes with `textContent` and copies server-rendered
(already escaped) `innerHTML` from a fresh fetch of the same page (`:33-66`).
No raw interpolation found.

**Redaction.** `netd.Redact` (`netd/redact.go:12-19`) removes only
`tskey-*` tokens; it is applied to every `tw-error` body (`netd/errors.go:121`,
`hostd/http.go:49`) and to every slog record through `RedactingHandler`.
Other secret shapes (OAuth client secrets are `tskey-client-*`, so covered;
custody keys and MAC keys never appear in strings) were not found in any
log or error path grepped. The upstream dial error includes a filesystem
path, not a secret: **SD-01**.

**Audit record content.** Egress records carry `Dst` as host:port and a
fixed detail (`hostd/internet.go:95`, `hostd/connect.go:172-210`,
`hostd/http.go:234`); no URL path or query, so no bearer tokens in query
strings reach the chain. Tenant notes are capped and attributed (section
4). `tw audit` renders through `auditfmt.Describe` and `tsafe`.

**Log lines.** netd logs internet egress at Debug with host:port and the
dialled address only (`netd/internet.go:187`); hostd logs the same at Info
(`hostd/internet.go:94`); the self-upgrade logs version and run ID only
(`hostd/upgrade.go:76,81`). No request headers, bodies or URLs with queries
are logged on the data plane.

## 7. Claims audit

| # | Claim | Enforcing line | Pinning test | Verdict |
|---|---|---|---|---|
| C1 | `docs/security-model.md:17-20`: identity from WhoIs; client copies of identity headers stripped by prefix | `netd/ingress.go:126-146,163-177` | `netd:TestStripIdentityHeadersPrefixes`, `netd:TestChain/ForgedIngressHeadersStripped`, `hostd:TestHostd/ForgedHeadersStripped` | accurate |
| C2 | `security-model.md:25-29`: hostd seals the caller; the platform checks the seal; a forged seal yields no caller | `hostd/http.go:117`, `hostd/sealcf.go:16`, `platform.js:551-559`, `tw-rt.js:846-880` | `hostd/gen:TestPythonCallerUnsealed`, H08 tests in the ledger | accurate; the in-workload replay gap is documented at `:509-522` |
| C3 | `security-model.md:333-335`: internet `fetch()` leaves from the host's network with no tailnet identity, identity headers stripped | `netd/internet.go:144-190`, `platform.js:596-598` | `netd:TestInternetEgress`, `hostd:TestWorkerInternetEgress` | accurate |
| C4 | `security-model.md:348`: TCP port 25 refused, audited as `deny` | `netd/publicip/ports.go`, `netd/internetports.go`, `sbxnet.go:360`, `hostd/http.go:234` | `netd/publicip:TestAllowlist`, `hostd:TestTCPEgressInternet` | accurate |
| C5 | `security-model.md:359-360`: the SSRF guard always applies (loopback, private, link-local incl. `169.254.169.254`, tailnet, host addresses) | `publicip.go:38-60`, `internet.go:115-125,167-170` | `netd/publicip:TestBlocked` + section 2 probe run | accurate; "host addresses" is a boot-time list (SD-02) |
| C6 | `security-model.md:409`: `get.sh`, `install.sh`, `tw upgrade` and self-upgrade verify the signed `SHA256SUMS` | `get.sh:84-96`, `install.sh:148-166`, `cmd/tw/upgradesig.go:40-62`, `hostd/upgradesig.go:15-27` | `make install-test`, `internal/releasesig` tests, `e2e-upgrade`, `e2e-tw-upgrade` | overstated in one case: `install.sh` only warns when `ssh-keygen` is missing (SD-03) |
| C7 | `security-model.md:411`: `getCaller` throws on a public request | `caller.ts:64-65`; netd never sets a caller for public (`public_serve.go:673`) | `hostd:TestPublicIngress` | accurate |
| C8 | `docs/public-ingress.md:156-158`: public kind can't be forged; `Tailscale-*`, `X-Forwarded-*`, `CF-*`, `x-tw-*` stripped | `public_serve.go:667-677`, `ingress.go:126` | `netd:TestPublicHeadersAndBlob` | accurate |
| C9 | `public-ingress.md:176-190`: no new objects, no spawn/kill, creation admitted never implied | `tw-rt.js:1627-1700`, `hostd/public.go` `admitPublic` | `hostd:TestPublicIngress`, `netd:TestPublic*` | accurate |
| C10 | `public-ingress.md:207-233`: limits table, per-IP and per-node | `public_serve.go:288-298,596-599`, `public_conns.go` | `TestPublicRateLimits`, `TestPublicBodyLimits`, `TestPublicTimeout`, `TestPublicMaxConns`, `internal/publicspec:TestEffective*` | accurate |
| C11 | `public-ingress.md:251`: the error page never includes the path, the detail or anything from the request | `netd/errors_html.go:66-105` | none found for the HTML body | accurate for netd's page; JSON errors from upstream do carry detail (SD-01) |
| C12 | `public-ingress.md:145`: `who.host` listed with no identity | `public_serve.go:673` copies the client's `Host` header | | accurate but should say it is client-supplied (doc nit, no finding) |
| C13 | `docs/COMPAT.md:140` (identity): `getCaller` from WireGuard, client copies stripped | as C1 | as C1 | accurate |
| C14 | `COMPAT.md:62`: private, link-local, loopback, tailnet and host addresses refused, checked on the address dialled after DNS | `internet.go:155-175` | `netd:TestInternetEgress` | accurate (no second lookup after the check) |
| C15 | `docs/egress-modes.md:17`: facet egress carries a MAC hostd verifies | `hostd/gen/mac.go:56-92`, `hostd/http.go` `egressObjHandler` | `hostd:TestHostd/EgressAttributedPerObject`, `security/attacks:TestRT05_EgressMACReplayRefused` | accurate |
| C16 | `docs/node-tier.md:34-49`: netd strips inbound `x-tw-*`/`cf-*`/forwarded; a tailnet client can't forge `x-tw-caller`; a local process can't produce a valid one | `ingress.go:126`, `node.go:405-442`, `js/packages/node/src/index.ts:106-140` | `e2e/node:TestNodeTier` | accurate; the key's residence in the process environment is stated at `:40` |
| C17 | `node-tier.md:56-63`: per-process proxy with Basic auth | `node.go:455` | `e2e/node:TestNodeTier` | accurate |
| C18 | `docs/upgrading.md:46-49`: `tw upgrade` checks the signature before anything in it runs; refuses unsigned | `upgrade.go:430` precedes `:503`; `upgradesig.go:40-62` | `e2e-tw-upgrade` | accurate (the hardened extractor runs first, by design, `upgrade.go:809-811`) |
| C19 | `upgrading.md:193-199`: each host checks the signature again | `hostd/upgrade.go:120-124` | `e2e-upgrade` | accurate; no monotonic check on the host (SD-04) |
| C20 | `docs/INSTALL.md:174-178`: `install.sh` refuses an unsigned or badly signed release unless `--allow-unsigned` | `install.sh:148-166` | `make install-test` | overstated: a missing `ssh-keygen` is a warning (SD-03) |

## 8. Findings

Verification: an independent second reader re-traced every finding on
2026-12-12 (`../AUDIT.md`, "Verification before filing"): SD-01…SD-08 all
CONFIRMED; SD-01's socket-path evidence was corrected (below); SD-05 was
executed as an overlay probe; SD-07 and SD-08 gained evidence.

All eight are Low. None meets the disclosure gate.

### SD-01 Public error responses leak the install path and workload name

- Severity: Low · Verdict: CONFIRMED (trace) · Boundary: B8 (internet ↔ workload)
- Evidence: `netd/public_serve.go:577` wraps the public response in
  `pubWriter`; `:711-714` hands the request to `cfg.Upstream`, hostd's
  `ingressHandler`. `pubWriter.writeErr` (`:520-530`) replaces only netd's
  own errors; an upstream JSON error passes through `WriteHeader`/`Write`
  (`:480-505`). Three upstream producers put internal names in `detail`:
  (a) `netd/ingress.go:209-214` `UnixUpstream.ErrorHandler` writes
  `"upstream: "+err.Error()`, which for a stopped or restarting workerd is
  `dial unix <state dir>/run/h/i<N>-<8hex>/ingress.sock: connect: no such file or directory`
  (the socket path is built in `hostd/gen/gen.go:172` and
  `hostd/workload.go:916-919` from the run dir, `hostd/state.go:299-311`; it
  carries no tenant or workload name, but the state dir is `~/.tailworks`,
  so on macOS it names the operator's login); (b) `hostd/http.go:108` `"workload "+o.Workload+" has no running instance"`;
  (c) `hostd/http.go:84` the stall-fence reason. `writeAPIError`
  (`hostd/http.go:44-56`) and `netd.WriteError` (`netd/errors.go:112-122`)
  copy `detail` into the body and redact only `tskey-*`. The JSON form is
  what `curl` and every non-browser client gets (`WantsHTML` picks HTML
  only for an `Accept` that prefers it).
- Already known? no (no LEDGER, RED-TEAM or issue entry on error detail; `limits.md` and `public-ingress.md:251` cover only netd's page).
- Verifier (2026-12-12): CONFIRMED; corrected the socket path above (the original trace named a tenant/workload path that does not exist), so the leak is the install path and the workload name, not a tenant ID.
- Fix sketch: in `servePublic`, give `pubWriter` a body filter for 5xx
  JSON from upstream (or have `ingressHandler` test `publicBlob(blob)` and
  use fixed details, and give `UnixUpstream` a public variant whose
  `ErrorHandler` omits `err.Error()`). Keep the full detail in the host
  log and audit (`public_rejected`), not the response.
- Pinning test: `netd:TestPublicUpstreamErrorIsGeneric` (public GET with
  the ingress socket removed: body has `upstream_unavailable`, no `/`,
  no `dial unix`, no operator login path, no workload name);
  `hostd:TestPublicIngress/NoInstanceDetail`.

### SD-02 The SSRF guard's "address of this host" list is a boot-time snapshot

- Severity: Low (Medium on a dual-stack host that binds services to a public address) · Verdict: CONFIRMED (trace) · Boundary: B11 (workload → internet)
- Evidence: `netd/registry.go:228` calls `r.RefreshHostIPs()` once in
  `netd.New`; `:232-244` is the only writer of `r.hostIPs`; `grep -rn
  RefreshHostIPs netd hostd cmd` finds no other caller. `netd/egress.go:323`
  and `netd/internet.go:125` consult that map. `hostd/internet.go:55`
  passes `Config.HostAddrs`, a static flag value (`hostd/host.go:303-304`,
  nil by default). Containers: `netd/sbxnet/sbxnet.go:150-155` snapshot
  `interfaceAddrs()` once per proxy (per container start). IPv6 temporary
  addresses rotate daily by default on macOS and Linux (RFC 8981), and a
  cloud VM's public address can change on a DHCP renew or an attached
  interface, so the list goes stale in ordinary operation, not only in
  attack scenarios.
- Impact: a workload may dial a service the host binds on a public address
  acquired after start (anything on `0.0.0.0:<port>` reached via that
  address, which cloud security groups often leave open from the host to
  itself). Loopback, private, link-local and tailnet addresses stay refused
  by `publicip.Blocked`, so the host API, mgmt's node and the LAN are not
  exposed by this.
- Already known? no.
- Fix sketch: refresh on an interval (30 s) and on interface change
  (`tailscale.com/net/netmon` is already in-process via tsnet); have
  `sbxnet` take a `func() []netip.Addr` instead of a slice. Add the
  IPv4-mapped, NAT64, 6to4, Teredo and `::/96` rows to `TestBlocked`.
- Pinning test: `netd:TestHostIPsRefresh` under `synctest`: a fake address
  source gains an address, the timer fires, `internetBlocked` refuses it;
  `netd/sbxnet:TestHostAddrsRefresh`.

### SD-03 install.sh installs unsigned code with a warning when ssh-keygen is absent

- Severity: Low · Verdict: CONFIRMED (trace) · Boundary: B9 (release ↔ host)
- Evidence: `scripts/install.sh:162-163`: `command -v ssh-keygen` fails →
  `say "WARNING: no ssh-keygen ... can't check SHA256SUMS.sig"` and the
  script continues to the checksum (`:174-179`), which is same-origin
  data. `scripts/get.sh:93` dies in the same case. `docs/INSTALL.md:174-178`
  says `install.sh` refuses an unsigned or badly signed release unless
  `--allow-unsigned`; `install.sh:16` documents the skip. `tw upgrade` and
  hostd verify in Go before `install.sh` runs, so only the hand-download
  path (`INSTALL.md:823-826`) is affected.
- Already known? partially: documented as intended in `install.sh:16`;
  not in the ledger or an issue.
- Fix sketch: `die` with the `--allow-unsigned` hint, as `get.sh` does;
  update `INSTALL.md:174-178` and the `install.sh` header.
- Pinning test: an `install-test` case with `PATH` lacking `ssh-keygen`
  expects a non-zero exit and the hint; with `--allow-unsigned` it installs.

### SD-04 hostd self-upgrade has no downgrade guard of its own

- Severity: Low · Verdict: CONFIRMED (trace) · Boundary: B10 (mgmt → host push)
- Evidence: `hostd/upgrade.go:128-131` checks the extracted `VERSION`
  equals the ordered version; nothing compares it to the running version.
  `cmd/tw/upgrade.go:461-465` refuses a release that is not newer; mgmt's
  plan blocks downgrades (`mgmt/upgrades_test.go:154-157`). So a host
  trusts mgmt not to order a signed-but-older release. mgmt is a trusted
  role (THREAT-MODEL B10), which is why this is Low, but every other
  verifier in the chain checks monotonicity itself.
- Already known? partially: ADR-041 §3 has a schema downgrade guard; the
  binary-version guard lives only in mgmt.
- Fix sketch: refuse an order whose version is ≤ the running version
  unless the order carries `allowDowngrade: true`, which mgmt sets only
  for an explicit `tw upgrade rollback`-style fleet action. Needs a
  decision (below).
- Pinning test: `hostd:TestSelfUpgradeRefusesDowngrade` with the existing
  test signers.

### SD-05 I5 gap: public route patterns reach the operator's terminal unescaped

- Severity: Low · Verdict: CONFIRMED (trace) · Boundary: tenant ↔ operator terminal (I5; same class as ledger H13)
- Evidence: route patterns come from the tenant's `tailworks.jsonc`;
  `internal/publicspec/publicspec.go:189` validates each with
  `validPattern` (`:252-273`), which refuses `?#%\ \t`, `//`, `.`, `..`
  and `/_tw`, but not control bytes (`\x1b`, `\r`, `\x00` survive
  `path.Clean`). `cmd/tw/public.go:131-139` (`printPublic`, called from `cmd/tw/app.go:599` on every deploy) prints
  `p.URL` and `strings.Join(p.Routes, " ")` with `fmt.Printf` and no
  `tsafe`; `cmd/tw/exposenames.go:71`, `images.go:193,206`,
  `approvers.go:110`, `telemetry.go:134-138` print without `tsafe` too
  (their inputs are mostly validated identifiers, see section 6).
  `TestValidatePatterns` (`publicspec_test.go:16`) has no control-byte
  case. In a multi-team tenancy (ADR-043) the tenant admin who writes the
  pattern and the operator who runs `tw status` are different people.
- Already known? partially: H13 / #150 fixed `ls`, `audit`, `status`
  tables; these commands were added after.
- Fix sketch: refuse `< 0x20` and `0x7f` in `validPattern` (input half,
  as #185 did for request paths and names); route the remaining raw
  prints in `cmd/tw/{public,exposenames,images,approvers,telemetry}.go`
  through `tsafe`; extend `cmd/tw/terminject_test.go` to walk these
  commands.
- Pinning test: `internal/publicspec:TestValidatePatterns` with
  `"/a\x1b[2J"`, `"/a\r\nb"`; `cmd/tw:TestTermInject/PublicRoutes`.

### SD-06 Release tarballs and sandbox images carry no build provenance attestation

- Severity: Low (hygiene) · Verdict: CONFIRMED (grep) · Boundary: B9
- Evidence: no `actions/attest-build-provenance`, SBOM or SLSA step in
  `.github/workflows/*.yml` (the only match is a comment in
  `publish-sandbox-images.yml:17`). The Ed25519 signature proves the
  release runner signed the bytes; it does not bind them to a workflow
  run and commit. npm packages do get provenance (`npm-publish.yml:16`).
- Already known? no.
- Fix sketch: `attest-build-provenance` on `dist/tailworks-*.tar.gz` and
  `dist/SHA256SUMS` (needs `id-token: write`, `attestations: write` on
  that job only) and on each pushed image digest; a `gh attestation
  verify` line in `INSTALL.md` "Verify a release" and in `release-check`.
- Pinning test: `scripts/release-check.sh` asserts the attestation exists
  for the tag (rehearsal mode skips).

### SD-07 check-secrets.sh looks for one secret shape

- Severity: Low (hygiene) · Verdict: CONFIRMED (read) · Boundary: B9 / repo
- Evidence: `scripts/check-secrets.sh:8-10` matches `tskey-(auth|client|api)-…`
  only; the rest is home directories and one phrase. No PEM private-key
  block, GitHub token (`ghp_`, `github_pat_`), AWS key (`AKIA`), npm token
  (`npm_`), or generic high-entropy check, and no scanner job in
  `ci.yml`/`nightly.yml` (grep for gitleaks/trufflehog: none). The
  release signing key is an SSH private key: a PEM block pattern is the
  one that would catch its accidental commit.
- Already known? no.
- Fix sketch: add patterns for `-----BEGIN [A-Z ]*PRIVATE KEY-----`,
  `ghp_[A-Za-z0-9]{36}`, `github_pat_`, `AKIA[0-9A-Z]{16}`,
  `npm_[A-Za-z0-9]{36}`, `xox[baprs]-`; or run `gitleaks` in CI with a
  checked-in allowlist (test fixtures that contain fake keys).
- Pinning test: a fixture under `scripts/testdata` that the check must
  flag, run by `make lint`.

### SD-08 Dependabot does not watch the guest image Dockerfile

- Severity: Low (hygiene) · Verdict: CONFIRMED (read) · Boundary: B9
- Evidence: `.github/dependabot.yml` configures `github-actions`, `gomod`
  and `npm`; `guest/images/Dockerfile.debian-trixie-python` pins a base
  image that nothing bumps. `docs/RELEASING.md:52-53` lists the manual
  pins (Go toolchain, Firecracker, kernel, Ubuntu base) but not this one.
- Already known? partially: RELEASING.md owns the manual-pin list; the Dockerfile is missing from it.
- Fix sketch: add a `docker` ecosystem entry for `/guest/images`, pin the
  base by digest, and add the row to RELEASING.md's table.
- Pinning test: none needed; `make test-images` already resolves digests.

### Observations that are not findings

- `Tailworks-Binding` is deliberately not in netd's strip list; the
  callee's `caller.tw` check and the egress-side removal make this
  accurate (`docs/security-model.md:538-542`, H-binding-wire).
- `cf.tailscale.requester.host` on public requests is the client's `Host`
  header; `public-ingress.md:145` should say so.
- Node-tier `TW_CALLER_KEY` and the proxy token live in the process
  environment, as `node-tier.md:40` states; whether the sandbox lets a
  same-uid process read them is the processes workstream's question.
- Documentation ranges, ORCHID and `192.88.99.0/24` are not in
  `blockedNets`; unrouted, harmless. NAT64 network-specific prefixes need
  `ExtraForbidden` by hand; one line of docs.
- The tailnet ingress has no body limit or deadline by documented design
  (`limits.md#tailnet-no-deadline`).

## 9. Issue drafts

Filed 2026-12-12 as #883–#890 (label `audit-2026-12`; tracking #855), in the order below.


### Public error bodies leak the install path and workload name to Funnel clients
- Workstream: security-dataplane
- Severity: Low · Verdict: CONFIRMED · Boundary: B8
- Evidence: `netd/public_serve.go:711-714` — public request handed to hostd's handler under `pubWriter`, whose `writeErr` (`:520-530`) replaces only netd's own errors; `netd/ingress.go:209-214` — `UnixUpstream.ErrorHandler` writes `"upstream: "+err.Error()` (the ingress socket path `<state>/run/h/i<N>-<8hex>/ingress.sock`, which names the operator's login on macOS); `hostd/http.go:84,108` — stall reason and `"workload <name> has no running instance"`; `hostd/http.go:49`, `netd/errors.go:121` — detail copied into the body, only `tskey-*` redacted
- Already known: no
- What to change: on the public path, replace upstream 5xx JSON bodies with a fixed `upstream_unavailable` body (a `pubWriter` body filter, or `ingressHandler` using fixed details when `publicBlob(blob)` and a public variant of `UnixUpstream` whose `ErrorHandler` omits `err.Error()`); keep the detail in the host log
- Done when: `netd:TestPublicUpstreamErrorIsGeneric` (socket removed → body has the code, no `/`, no `dial unix`, no operator login path, no workload name) and `hostd:TestPublicIngress/NoInstanceDetail` pass; tailnet callers still get the full detail (`netd:TestChain` unchanged)
- Suites to run: `make lint test`; `make e2e-public` if a tailnet is available (say so otherwise)
- Labels: audit-2026-12, security, agent-ready

### SSRF guard: refresh the host's own addresses after start
- Workstream: security-dataplane
- Severity: Low · Verdict: CONFIRMED · Boundary: B11
- Evidence: `netd/registry.go:228` — `RefreshHostIPs` called once in `New`, no other caller in `netd`, `hostd`, `cmd`; `netd/egress.go:323`, `netd/internet.go:125` — the stale map is the "address of this host" check; `hostd/internet.go:55`, `hostd/host.go:303-304` — `HostAddrs` is a static flag, nil by default; `netd/sbxnet/sbxnet.go:150-155` — containers snapshot once per proxy
- Already known: no
- What to change: a `netd` refresher (30 s ticker plus `netmon` change callback) that calls `RefreshHostIPs`; `sbxnet.Config.HostAddrs` becomes a `func() []netip.Addr` (nil → `interfaceAddrs()` on each check, or a cached copy the refresher updates); add IPv4-mapped, `::/96`, NAT64, 6to4 and Teredo rows to `netd/publicip:TestBlocked`
- Done when: `netd:TestHostIPsRefresh` (synctest: an address appears, the ticker fires, `internetBlocked` refuses it) and `netd/sbxnet:TestHostAddrsRefresh` pass; `TestBlocked` has the new rows
- Suites to run: `make lint test`; `make e2e-container` for the sbxnet change (Docker)
- Labels: audit-2026-12, security, agent-ready

### install.sh: refuse to install when ssh-keygen is missing, as get.sh does
- Workstream: security-dataplane
- Severity: Low · Verdict: CONFIRMED · Boundary: B9
- Evidence: `scripts/install.sh:162-163` — warning, then continues to the same-origin checksum at `:174-179`; `scripts/get.sh:93` — `die "needs ssh-keygen"`; `docs/INSTALL.md:174-178` — says `install.sh` refuses unless `--allow-unsigned`
- Already known: partially: `install.sh:16` documents the skip as intended
- What to change: `die` with the `--allow-unsigned` hint when `ssh-keygen` is missing and the release is signed; fix the header comment and `INSTALL.md`
- Done when: an `install-test` case with a `PATH` without `ssh-keygen` fails with the hint and succeeds with `--allow-unsigned`; `make install-test` green
- Suites to run: `make install-test`, `make lint-docs`
- Labels: audit-2026-12, security, agent-ready

### hostd self-upgrade: refuse a downgrade order unless mgmt marks it as one
- Workstream: security-dataplane
- Severity: Low · Verdict: CONFIRMED · Boundary: B10
- Evidence: `hostd/upgrade.go:128-131` — only `VERSION == ordered` is checked; `cmd/tw/upgrade.go:461-465` — the CLI refuses non-newer releases; `mgmt/upgrades_test.go:154-157` — mgmt blocks downgrades in its plan, so the host relies on mgmt
- Already known: partially: ADR-041 §3 guards schema downgrades; no host-side binary guard
- What to change: compare the ordered version with `version.Version` in `upgradeHandler`; refuse `≤` unless the order carries `allowDowngrade: true`; mgmt sets it only for an explicit rollback run (`api/openapi.yaml` `UpgradeOrder`, then `make api`)
- Done when: `hostd:TestSelfUpgradeRefusesDowngrade` passes; `make e2e-upgrade` green
- Suites to run: `make lint test`, `make e2e-upgrade`, `make e2e-multimgmt` (push API)
- Labels: audit-2026-12, security, needs-decision
- Decision needed (needs-decision only): (a) host refuses downgrades unless flagged by mgmt (recommended: cheap, matches the CLI and get.sh, keeps fleet rollback possible through an explicit flag); (b) document mgmt as the sole guard and close. Meanwhile the host trusts mgmt, which THREAT-MODEL B10 already assumes.

### I5: control bytes in public route patterns; tsafe for tw public/expose/images/approvers/telemetry
- Workstream: security-dataplane
- Severity: Low · Verdict: CONFIRMED · Boundary: tenant ↔ operator terminal (I5)
- Evidence: `internal/publicspec/publicspec.go:259` — `validPattern` refuses `?#%\ \t` only, `path.Clean` keeps `\x1b`; `cmd/tw/public.go:131-139` — `printPublic` prints `p.URL` and the joined routes raw; `cmd/tw/exposenames.go:71`, `images.go:193,206`, `approvers.go:110`, `telemetry.go:134-138` — no `tsafe`; `publicspec_test.go:16` — no control-byte case
- Already known: partially: H13 / #150 covered `ls`, `audit`, `status` tables
- What to change: refuse `< 0x20` and `0x7f` in `validPattern`; wrap the listed prints in `tsafe`/`tsafeAll`; extend `cmd/tw/terminject_test.go` to these commands
- Done when: `TestValidatePatterns` refuses `"/a\x1b[2J"` and `"/a\r\nb"`; `cmd/tw:TestTermInject` covers `public`, `expose ls`, `images ls`; `make lint test` green
- Suites to run: `make lint test`, `make cli-docs` if help text changes
- Labels: audit-2026-12, security, agent-ready

### Attest build provenance for release tarballs and sandbox images
- Workstream: security-dataplane
- Severity: Low · Verdict: CONFIRMED · Boundary: B9
- Evidence: `.github/workflows/release.yml:452-490` — signs `SHA256SUMS` with the pinned key, no attestation step; `publish-sandbox-images.yml:54-86` — pushes digests, no attestation; `npm-publish.yml:16` — npm packages already get provenance
- Already known: no
- What to change: `actions/attest-build-provenance` (SHA-pinned) on `dist/tailworks-*.tar.gz` and `dist/SHA256SUMS` with `id-token: write` and `attestations: write` on that job only; the same for each image digest; a `gh attestation verify` example in `INSTALL.md` "Verify a release"; `release-check.sh` asserts the attestation after the upload
- Done when: a rehearsal run shows attestations on the tag and `gh attestation verify dist/SHA256SUMS -R rosskukulinski/tailworks` succeeds; docs updated
- Suites to run: release rehearsal (`workflow_dispatch`), `make lint-docs`
- Labels: audit-2026-12, security, agent-ready

### check-secrets.sh: add private-key, GitHub, AWS and npm token patterns
- Workstream: security-dataplane
- Severity: Low · Verdict: CONFIRMED · Boundary: B9
- Evidence: `scripts/check-secrets.sh:8-10` — only `tskey-*`; no scanner in `ci.yml` or `nightly.yml`; the release signing key is an SSH private key with no pattern that would catch it; the repository's GitHub-native secret scanning, push protection and Dependabot security updates are all disabled (verifier, `gh api repos/.../` security settings, 2026-12-12), so nothing else catches a committed key either
- Already known: no
- What to change: add `-----BEGIN [A-Z ]*PRIVATE KEY-----`, `ghp_[A-Za-z0-9]{36}`, `github_pat_[A-Za-z0-9_]{20,}`, `AKIA[0-9A-Z]{16}`, `npm_[A-Za-z0-9]{36}`, `xox[baprs]-[A-Za-z0-9-]+`, each with an allowlist for fixtures; or a SHA-pinned `gitleaks` step with a checked-in config. Separately (maintainer, repo settings): turn on GitHub secret scanning, push protection and Dependabot security updates
- Done when: a fixture file under `scripts/testdata/` is flagged by the check in a test, `make lint` is green on the tree, and the three repository settings report enabled
- Suites to run: `make lint`
- Labels: audit-2026-12, security, agent-ready

### Dependabot: watch guest/images Dockerfile and list it among the manual pins
- Workstream: security-dataplane
- Severity: Low · Verdict: CONFIRMED · Boundary: B9
- Evidence: `.github/dependabot.yml` — no `docker` ecosystem; `guest/images/Dockerfile.debian-trixie-python` — both `FROM` lines (`debian:trixie` and `docker.io/cloudflare/sandbox:1.0.1`) are pinned by tag, not digest, and watched by nothing automated; `docs/RELEASING.md:52-53` — manual-pin list omits it
- Already known: partially: RELEASING.md owns the manual-pin list
- What to change: add a `docker` entry for `/guest/images`; pin both `FROM` images by digest; add the row to RELEASING.md's upstream table
- Done when: Dependabot opens (or would open) a PR for the base image; `make test-images` green
- Suites to run: `make test-images` (Docker)
- Labels: audit-2026-12, security, agent-ready

## 10. Proposed LEDGER rows

| ID | Severity | Attacker | Hypothesis / finding |
|---|---|---|---|
| H-public-error-detail | Low | Internet client (Funnel) | A public client learns the install path (operator login on macOS) and the workload name from upstream 5xx `detail` while a workload is down; netd's `pubWriter` replaces only its own errors. SD-01. |
| H-hostips-snapshot | Low | Hostile tenant code (B11) | netd's "address of this host" SSRF list is read once at start; an address acquired later (IPv6 temporary rotation, DHCP) is dialable. SD-02. |
| H-install-no-sshkeygen | Low | Network / mirror (B9) | `install.sh` warns and installs when `ssh-keygen` is missing; `get.sh` dies. SD-03. |
| H-hostd-downgrade-order | Low | Compromised mgmt (B10) | hostd installs any signed release whose `VERSION` matches the order, including an older one; only mgmt and the CLI check monotonicity. SD-04. |
| H-i5-public-routes | Low | Tenant admin → operator terminal | `validPattern` admits control bytes in public route patterns and `tw` prints them raw in `printPublic`, `expose ls`, `images ls`. SD-05. |
| H-no-provenance | Low | Supply chain (B9) | Tarballs and images have a signature but no build provenance attestation; npm packages do. SD-06. |
| H-check-secrets-shapes | Low | Repo hygiene | `check-secrets.sh` matches only `tskey-*`; a committed SSH private key would pass. SD-07. |
| H-dependabot-docker | Low | Supply chain (B9) | The guest image Dockerfile's base is pinned by nothing automated and absent from the manual-pin list. SD-08. |
