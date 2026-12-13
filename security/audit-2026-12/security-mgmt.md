# Control-plane security audit (mgmt) — 2026-12

Workstream `security-mgmt` of the 2026-12 audit programme. Scope: `mgmt/`,
`api/openapi.yaml`, `internal/mgmtd`, `internal/{approvecap,caps,nodecert,policy,tsapi,headscale,features,version/protocols}`,
`mgmt/migrations/`. Method: code review at master `ae6ab507` (worktree
`stoic-deer`), hermetic only. Evidence standard: `security/LOOP.md` hard
rule 6 (CONFIRMED = re-read `file:line` trace or executed test; otherwise
PLAUSIBLE). Every finding says whether the red team (LEDGER / RED-TEAM /
THREAT-MODEL / closed `security` issues) already knew it.

**1 finding was withheld under the disclosure gate (severity: Critical) until
its fix landed.** It is `H-release-artifact-path` in `../LEDGER.md`: the
release-artifact routes passed their two path parameters to the filesystem
unvalidated, so a registered host could read outside the release directory.
Fixed and merged in #959 (`mgmt/release_paths.go`,
`mgmt.TestReleaseArtifactPathConfined`); the systemic follow-up is #970.

Status: COMPLETE.

## 1. Route authorization matrix

124 operationIds in `api/openapi.yaml`, each with an `x-tw-role`. The gate is
layered: `roleGate` (`mgmt/v1.go:1510`) maps the spec role to a check in
`roleAllowed`; for any `tenant:<action>` role it then runs `tenantGate`
(`mgmt/tenantscope.go`), which binds the **path** tenant to the caller's
`tenant-admin` grants. Handlers additionally call `tenantOK` /
`tenantListScope` where the tenant is in the request **body** or where a list
could leak across tenants (the `tenantCheckedInHandler` set of 11 ops, all
verified to scope: `mgmt/v1.go:842,882,922,932,960,1040,1096,1116,1213,1337`,
`ListTenants` filtered at `mgmt/v1.go:403`). Host writes are fenced by lease
epoch (`requireLease`/`hostScope`/`fenceStore`, invariant I1).

The full generated operationId → route → role → handler → (fence / tenant /
audit / body-limit / paging) table is in the audit workspace
(`/tmp/tw-audit-2026-12/opmap.md`, 124 rows) and is reproducible with
`python3 /tmp/tw-audit-2026-12/opmap.py`. Markers there are heuristic (they
detect handler- and first-level-service checks only, not middleware), so the
table is a reconnaissance aid; the verdicts below come from reading each site.

**Diff vs RED-TEAM Pass 3.** Pass 3's route reasoning (RT3-01/02/12 host
writes, RT3-05 audit ingest, RT3-14 host enumeration) still holds: every
host-sourced write to an object/deployment/store/queue/volume/container goes
through a lease fence (`CreateObject` `mgmt/v1.go:972`, `UpdateObject`/`Ready`
`:1113`, `CreateObjectCredential` `:1240`, `CreateVolumeKeyGrant` `:1399`,
store/queue ops via `fenceStore`/`authorizeQueue`). No new unlisted route, no
identity-from-body, no missing path-tenant binding was found. New observations
below (SM-02…SM-07) are narrower than Pass 3's and mostly hardening.

**Anomalies flagged (all run down in §8):**

- `R2ReferencedBlobs` (`admin|host`, `mgmt/r2refs.go:94`) — no host-lease or
  host-serves-tenant check; role carries no `tenant:*`, so `tenantGate` does
  not run. SM-02.
- `GetCertificate` (`admin|host`, `mgmt/v1.go:1291`) — unscoped by design for
  cross-tenant service calls; a minor tombstone info leak. SM-03.
- `roleGate` host `/v1/hosts/{id}` path binding reads decoded `r.URL.Path`
  while `tenantGate` reads `EscapedPath()` — safe only because `validHostID`
  forbids `/`. SM-05 (hardening).

**Routes with no `tenant:*` role but a tenant in the path** (`admin|host`
only): `ReadStoreJournal`, `AppendStoreJournal`, `ReportStoreStatus` (store
fence covers the host), `GetQueue`/`SendQueueMessages`/`PullQueueMessages`/
`AckQueueMessages` (queue fence covers the host), `R2ReferencedBlobs` (SM-02).
All destructive routes carry an audit kind (`audit` marker present); lists
carry a `PageMaxLimit = 500` cap (`mgmt/page.go`), except host-privileged
reads that pass `Limit: 0` deliberately (`ListObjects`/`ListTenants` for hosts).

## 2. MCP tools matrix (`POST /mcp`, B7)

`mgmt/mcp.go`. Stateless JSON-RPC; browsers refused; host principals 403;
non-POST 405; 64 MiB body. Tools and their gate:

| tool | kind | grant check | destructive | audit |
|---|---|---|---|---|
| `whoami`, `status`, `ls`, `logs`, `audit` | read | admin, or any `cap/mcp` holder | no | read-only |
| `deploy` | write | `cap/mcp` value naming it, or admin | no | `deploy` |
| `kill`, `undeploy` | destructive | `cap/mcp` value must name the tool, even for admins | yes | `kill`/`undeploy`, `reason` required |

Key control (verified): a non-scoped tailnet caller admitted by `cap/mcp` runs
tools **as admin** (`p.Caps += AdminCap` in `mcpCtx.call`), but destructive
tools still require the grant to name them (`mcpAllowed`), so `cap/mcp: [{}]`
grants read + deploy, never kill/undeploy. A tenant-admin `mcp` grant value
runs as the caller (tenant-scoped), not admin. `Tw-MCP-Tools` narrows the set
and only on the local socket enables destructive. This matches `docs/agents.md`
lines 144-180 and `docs/teams.md` 131-140. No gap found.

## 3. Crypto and custody

All CONFIRMED holding:

- **Secret sealing.** `FileCustody` (`mgmt/custody.go`) is AES-256-GCM, a fresh
  random 96-bit nonce per `Put`, the entry name bound as AAD; key `custody.key`
  is 0600 in a 0700 dir. Matches `docs/secrets.md:156-162`. `SetecCustody`
  sends `Sec-X-Tailscale-No-Browsers`, 15 s timeout, never echoes the body.
- **Replica agreement.** `LoadSharedIDSecret`/`ChooseSecret`
  (`mgmt/sharedsecret.go`) pick a stable shared secret so replicas seal/open
  consistently.
- **Secret release at epoch.** `ReleaseSecrets` is fenced
  (`mgmt/secrets.go:233`): a secret grant is answered only to the host holding
  the workload's lease at the request's epoch (ADR-034). `PUT` never echoes a
  decoder error and sets `Cache-Control: no-store`.
- **Node certs.** `internal/nodecert` is ed25519, domain-separated
  (`tw-nodecert-v1\n`), TTL 24 h, 300 s iat skew. OBO root key is a per-tenant
  ed25519 seed in custody (`mgmt/obo.go`).
- **Audit hash chain.** `Canonicalize` sorts keys, `UseNumber`, no HTML escape,
  drops `hash`/`hostSig`; `HashRecord` is SHA-256 hex; `hostSig` is ed25519
  over the hex hash under a key pinned at first host registration
  (`mgmt/service.go:493-600`); `VerifyChain` checks seq gaps, both raw and
  column prevHash, hostSig, head, retention checkpoint; `IngestAudit` requires
  `hostSig` and runs `checkAuditSource`. (RT3-05's "hostSig optional" is fixed.)
- **Randomness / IDs.** `newID`/`traceID` use `crypto/rand`
  (`mgmt/service.go:339-349`); `math/rand/v2` appears only for throttle jitter.
- **Constant-time compares.** Host token (`LocalHandler`) and one-time
  registration secret (`subtle.ConstantTimeCompare` of hashes,
  `mgmt/service.go`) are constant-time.
- **Key material at rest/in logs.** OAuth client and Headscale key files must be
  0600 (`internal/tsapi/oauth.go:68` mode&0o077 check; `mgmt/headscale.go`
  absolute + 0600 + Bearer). `TokenResponse.String` is redacted; mint logs
  `key_id` only.

Residual (SM-04): `IngestAudit`'s `servedBy` check is "now or earlier", and the
record `ts` is host-controlled — a formerly-assigned host can still write
signed, chain-valid records about an object now served elsewhere. Low/Info,
forensic-ordering only; partially RT3-05.

## 4. Store layer

- **SQL.** All queries in `mgmt/sqlstore.go` are parameterized; only
  column-constant strings are concatenated; `limitClause` takes an int;
  `afterKey`/`IN (…)` use placeholders. No string-built predicate from user
  input found. CONFIRMED.
- **Lease conditional writes.** `checkFence` (`mgmt/sqlstore.go:1566`) runs
  inside the tx (`FOR SHARE` on Postgres); `Acquire`/`Renew`/`Move`/`Release`
  are single conditional writes with `RETURNING`. Epoch 0 = holder-only fence.
- **SQLite vs Postgres.** SQLite DSN pins `_txlock=immediate`, WAL,
  `busy_timeout(10000)`, `SetMaxOpenConns(1)`; store clock uses
  `clock_timestamp()` on Postgres and a single-conn clock on SQLite
  (`mgmt/storeclock.go`). Conditional-write semantics match across both.
- **Migrations.** Reviewed `mgmt/migrations/`; forward-only, additive; no
  destructive column drops on the hot path (ADR-041). No injection surface.

## 5. Admin UI / browser (B6)

- **CSRF / rebinding.** `browserGuard` (`mgmt/server.go`) requires
  `Sec-Fetch-Site` same-origin/none, `Origin` equal to `Host` and allowlisted,
  and `X-Tw-UI: 1` on `/v1` browser mutations; `HostAllowlist`
  (`mgmt/hostguard.go`, wired at `internal/mgmtd/mgmtd.go:382`) answers 421 to a
  foreign `Host` (DNS-rebinding). Matches `docs/security-model.md:406` and is
  pinned by `TestHostGuardRebinding`, `TestBrowserGuardOriginAllowlist`
  (LEDGER H-105).
- **Template escaping.** UI renders through `html/template`; CSP
  `default-src 'self'`. The one `template.HTML` is in `since()`
  (`mgmt/ui/views.go`) over a fixed duration string, no user data. The new
  HTML error page (`mgmt/errors_html.go`) routes every field through
  `html/template` and, for `misdirected_request`, suppresses the Host echo and
  shows only allowlisted names. CONFIRMED safe.
- **In-process client.** `uiTransport`/`uiclient.go` carries the browser
  principal into an in-process `/v1` client — it legitimately bypasses the
  outer limiter and `browserGuard`, which already ran on the browser request.

## 6. Availability

- **Rate / in-flight.** `APILimiter` (`mgmt/ratelimit.go`): 100 rps non-host,
  1000 host, burst 2×; 256 shared in-flight for non-host callers; local exempt.
  Documented in `docs/limits.md:515-529`.
- **Body limits.** `readJSON` 64 MiB (admin/tenant-admin); host bodies 1 MiB
  except audit (64 MiB) and store append/rejournal; secrets PUT 64 KiB; webhook
  PUT 128 KiB; artifact upload 2 GiB. D1 body 8 MiB.
- **Paging.** `PageMaxLimit = 500`; lists carry it, except deliberate host
  `Limit: 0` scans.
- **Findings.** SM-06: the 256 shared non-host in-flight slots are shared by
  all tenant-admin and MCP callers; a holder issuing slow requests (e.g.
  repeated `POST …/notifications/test`, 10 s each) can occupy slots and crowd
  out admins. The 403 path runs WhoIs before the limiter. `ListHosts` is a full
  scan per host request. Low/hardening.
- Webhook delivery (SSRF/timeouts/retries) → SM-01 below.

## 7. Claims audit

| Claim (doc) | Enforced at | Pinning test | Verdict |
|---|---|---|---|
| Secrets AES-256-GCM, name as AAD; DB never holds a value (`security-model.md:415`, `secrets.md:156`) | `mgmt/custody.go` Put/Open | custody unit tests | TRUE |
| Secret released only to the lease-holding host at the epoch (`secrets.md:160`) | `mgmt/secrets.go:233` (`ReleaseSecrets` fence) | `TestRT3_HostWritesAreLeaseBound` + grant tests | TRUE |
| Every host write fenced by lease epoch (`security-model.md:405`) | `requireLease`/`checkFence` (`mgmt/v1.go:123`, `sqlstore.go:1566`) | `mgmt.TestRT3_HostWritesAreLeaseBound` | TRUE |
| Browser mutations need same-origin Origin/Sec-Fetch-Site; Host names mgmt (`security-model.md:406`) | `browserGuard`, `HostAllowlist` | `TestBrowserGuardOriginAllowlist`, `TestHostGuardRebinding` | TRUE |
| Audit trail hash-chained; truncation/gaps show (`security-model.md:424`) | `VerifyChain`, `IngestAudit` | audit chain tests | TRUE |
| Destructive MCP tools need the grant to name them, even for admins (`agents.md:174`) | `mcpAllowed` (`mgmt/mcp.go`) | MCP tests | TRUE |
| Each tenant-admin grant value checked on its own; no wildcard (`teams.md:106,118`) | `parseTenantGrants` (DisallowUnknownFields), `tenantGate` | `TestTenantRolesConsistent` (`mgmt/tenantscope_test.go:101`) | TRUE |
| Approver checked by tailnet grant before deciding (`approvals.md:7`) | `approvecap.MayDecide`, `DecideApproval` | approvals tests | TRUE |
| Values never on the command line (`secrets.md:80`) | CLI-side (out of mgmt scope) | — | not in scope |
| Release can be ordered by mgmt but not signed by it (`security-model.md:409`) | signature verified in `tw`/`hostd` (`hostd/upgrade.go`) against built-in keys | upgrade tests | TRUE |

## 8. Findings

Verification: an independent second reader re-traced every finding on
2026-12-12 (`../AUDIT.md`, "Verification before filing"): SM-01, SM-05,
SM-06, SM-07 CONFIRMED; SM-04 CONFIRMED as PLAUSIBLE; SM-02 DOWNGRADED to Info
(documented design, not filed); SM-03 ALREADY-KNOWN (LEDGER H14, not filed);
SM-07's line corrected to `mgmt/v1.go:978`.

### SM-01 (Medium, CONFIRMED) — Webhook delivery SSRF guard is narrower than netd's and is a tenant-reachable probe oracle
- Boundary: B10-adjacent (mgmt → network). Verdict CONFIRMED.
- Evidence: `mgmt/notify.go` `notifyClient` refuses only unspecified /
  link-local / loopback destinations; RFC1918, ULA, and the host's own LAN
  addresses are allowed. Tailnet targets (one-label, `*.ts.net`, `100.64/10`,
  `fd7a:115c:a1e0::/48`) are dialed with mgmt's **own** tsnet identity
  (`tag:tw-mgmt`) via `TailnetDial`, with attacker-influenced headers (minus the
  reserved set). `TestTenantNotifications` (`mgmt/notify.go:557`, role
  `admin|tenant:deploy`) returns `{Delivered, Status, Error}` synchronously — a
  status/error oracle. No redirects; 10 s timeout; 3 attempts; body is fixed
  JSON and the response is discarded.
- Already known: partially — ADR-047 §5 documents the loopback/link-local/
  unspecified refusal as the intended policy; the RFC1918/host-own reachability
  and the confused-deputy dial with `tag:tw-mgmt` are not threat-modelled.
- Impact: a tenant admin with `deploy` can probe LAN/host-local services and
  tailnet nodes (existence + response status/timing) as mgmt's node.
- This is a product decision (operators may legitimately use LAN webhooks) →
  `needs-decision`.

### SM-02 (Info, CONFIRMED; by design) — `R2ReferencedBlobs` has no host-lease or host-serves-tenant check
- Boundary: B4. Verdict CONFIRMED.
- Evidence: handler `mgmt/r2refs.go:94` (role `admin|host`, so `tenantGate`
  does not run — no `tenant:*`); service `mgmt/r2refs.go:24` takes
  `tenantID, workload, name, ids` and calls `GetStore`/`ReadStore` with no
  lease or host-scope check. Any registered host may pass any
  tenant/workload/store plus up to `r2RefsMaxIDs` 32-hex IDs and learn which are
  referenced.
- Impact: cross-tenant existence oracle for blob IDs the caller already holds
  (IDs are 128-bit, unguessable), so disclosure is limited. Low.
- Already known: partially — the no-lease read is documented design
  (`docs/design/adr/036-r2-buckets.md:167` and the header comment of
  `mgmt/r2refs.go:3-8`); adjacent to H-r2group #348 (prefix scoping).
- Verifier (2026-12-12): DOWNGRADED to Info. The oracle needs a 128-bit ID the
  caller already holds, and the design is disclosed. Not filed as an issue;
  recorded here.

### SM-03 (Info/Low, CONFIRMED) — `GetCertificate` is unscoped for hosts
- Boundary: B4. Verdict CONFIRMED.
- Evidence: `mgmt/v1.go:1291`, role `admin|host`, resolves a node cert by
  `stableNodeID` with no host/tenant scope. By design (cross-tenant service
  calls need any tenant's cert), but it lets a host confirm a `stableNodeID`
  exists (tombstone/existence leak). Low.
- Already known: yes — LEDGER row H14 records that `GET /v1/certificates` stays
  open to any peer by design. Verifier (2026-12-12): ALREADY-KNOWN; nothing to
  file.

### SM-04 (Low/Info, PLAUSIBLE) — Audit ingest `servedBy` is "now or earlier" and `ts` is host-controlled
- Boundary: B4. Verdict PLAUSIBLE (design read, not a single-line trace).
- Evidence: `mgmt/service.go:3040-3230` `checkAuditSource`/`IngestAudit`.
- Impact: a formerly-assigned host can write signed, chain-valid records about
  an object now served elsewhere, with a host-chosen timestamp — forensic
  interleaving, not forgery of another host's signature.
- Already known: partially — RT3-05.

### SM-05 (Info, CONFIRMED) — `roleGate` host path binding decodes `r.URL.Path`; `tenantGate` uses `EscapedPath()`
- Evidence: `mgmt/v1.go:1510-1562` (host `/v1/hosts/{id}` path parts from
  decoded `r.URL.Path`) vs `mgmt/tenantscope.go` (`EscapedPath()` then
  unescape). Safe today only because `validHostID` forbids `/`. Hardening:
  use one decoding discipline. Already known: no.

### SM-06 (Low, CONFIRMED) — Shared non-host in-flight pool is exhaustible by slow tenant-admin/MCP requests
- Evidence: `mgmt/ratelimit.go` (256 shared slots for all non-host callers);
  `TestTenantNotifications` and similar can hold a slot ~10 s. The limiter sits
  inside `TailnetHandler` after the 403 path. Low/availability hardening.
- Already known: partially — #115 decided the global limits but not per-caller
  fairness of the in-flight pool.

### SM-07 (Info, nit) — Dead `if p.Kind == "host" {}` block in `CreateObject` handler
- Evidence: `mgmt/v1.go` `CreateObject` handler has an empty
  `if p := principalOf(r.Context()); p.Kind == "host" { }`. No effect; remove.
- Already known: no.

### Withheld until fixed (Critical, CONFIRMED): release-artifact path traversal

`GET`/`PUT /v1/releases/{version}/artifacts/{name}` (`mgmt/v1_upgrades.go`)
joined `version` and `name` onto the release directory without checking them;
the spec's `pattern`s were not enforced at runtime, and a percent-encoded
separator inside one segment survives the router's path cleaning. The GET
route is open to the `host` role, so any registered host could read any file
mgmt's uid can read (custody key, database, node key). Withheld from this
report under the gate in `../AUDIT.md` until the fix merged: #959 validates
both parameters against the spec patterns, answers `400` with an audited
`deny`, and opens through `os.OpenRoot`. Ledger row `H-release-artifact-path`
(**fixed**); follow-up #970 (enforce every spec pattern) and #971 (custody-key
rotation, since there was no remedy for an exposed state directory).

## 9. Issue drafts

Filed 2026-12-12 as #878–#882 (label `audit-2026-12`; tracking #855), in the order below.


### Webhook/notification delivery: decide the SSRF egress policy and whether `notifications/test` is a tenant-reachable probe
- Workstream: security-mgmt
- Severity: Medium · Verdict: CONFIRMED · Boundary: B10 (mgmt → network)
- Evidence: `mgmt/notify.go` `notifyClient` (refuses only unspecified/link-local/loopback — RFC1918, ULA and host-own addresses allowed); tailnet targets dialed as `tag:tw-mgmt` via `TailnetDial`; `mgmt/notify.go:557` `TestTenantNotifications` returns status/error synchronously to a tenant admin with `deploy`.
- Already known: partially: ADR-047 §5 documents the loopback/link-local refusal as the intended policy; RFC1918/host-own and the confused-deputy dial are not threat-modelled.
- What to change: decide the destination policy (options below). If restricting, extend the guard to refuse RFC1918/ULA/host-own unless an operator opt-in names them, and reuse netd's resolver-answer check; consider making `notifications/test` return a coarse ok/fail rather than status+timing.
- Done when: a test drives `notifyClient` against a loopback/RFC1918/host-own target and asserts the decided behaviour; `TestNotifyDialPolicy` (`mgmt/notify_test.go:169`) is extended; ADR-047 updated.
- Suites to run: `make test`; `make e2e-multimgmt` if delivery wiring changes.
- Labels: audit-2026-12, security, needs-decision
- Decision needed: (a) keep current behaviour, document the probe surface in THREAT-MODEL under B10 and accept it (operators may need LAN webhooks); (b) refuse RFC1918/ULA/host-own by default with an operator opt-in list; (c) (b) plus coarsen `notifications/test` output. Recommendation: (b). Meanwhile the behaviour is unchanged and documented.

### Harden audit ingest ordering: bound `servedBy` to the current assignment and clamp host-supplied `ts`
- Workstream: security-mgmt
- Severity: Low · Verdict: PLAUSIBLE · Boundary: B4
- Evidence: `mgmt/service.go:3040-3230` (`checkAuditSource` accepts "now or earlier"; `ts` is host-controlled).
- Already known: partially: RT3-05.
- What to change: decide whether a formerly-assigned host may still append records about an object now served elsewhere; if not, reject when `servedBy` is no longer current. Clamp/annotate out-of-range `ts`.
- Done when: a test shows a stale-assignment host's audit append is refused (or clearly marked) while the current host's succeeds.
- Suites to run: `make test`; `make e2e-multimgmt`.
- Labels: audit-2026-12, security, needs-decision
- Decision needed: strict (reject stale `servedBy`) vs lenient-but-annotated. Recommendation: annotate now (cheap, keeps forensic completeness), revisit strict with the retention design. Meanwhile records remain chain-valid and attributable.

### Unify path-parameter decoding between `roleGate` and `tenantGate`
- Workstream: security-mgmt
- Severity: Info · Verdict: CONFIRMED · Boundary: B4/B6
- Evidence: `mgmt/v1.go:1510-1562` (decoded `r.URL.Path`) vs `mgmt/tenantscope.go` (`EscapedPath()`); safe only because `validHostID` forbids `/`.
- Already known: no.
- What to change: read path params one way (prefer `EscapedPath()` + explicit unescape) in both gates.
- Done when: a test asserts `/v1/hosts/{id}` with an encoded slash in `id` is rejected consistently.
- Suites to run: `make test`.
- Labels: audit-2026-12, security, agent-ready

### Per-caller fairness for the shared mgmt in-flight pool
- Workstream: security-mgmt
- Severity: Low · Verdict: CONFIRMED · Boundary: B6/B7
- Evidence: `mgmt/ratelimit.go` (256 slots shared across all non-host callers); slow endpoints (`notifications/test`, ~10 s) can hold slots.
- Already known: partially: #115.
- What to change: cap in-flight slots per WhoIs node (sub-share of the 256) so one tenant admin/MCP holder can't crowd out admins; keep the global cap.
- Done when: a test shows one caller saturating its sub-share still leaves slots for another caller.
- Suites to run: `make test`.
- Labels: audit-2026-12, security, agent-ready

### Remove dead host branch in `CreateObject` handler
- Workstream: security-mgmt
- Severity: Info (nit) · Verdict: CONFIRMED · Boundary: n/a
- Evidence: empty `if … p.Kind == "host" { }` in `CreateObject` (`mgmt/v1.go:978`).
- Already known: no.
- What to change: delete the empty block.
- Done when: `make lint` clean; behaviour unchanged.
- Suites to run: `make lint test`.
- Labels: audit-2026-12, security, agent-ready

## 10. Proposed LEDGER rows

Add on fix (one line each; the Critical row, `H-release-artifact-path`, landed with #959):

```
| H-notify-ssrf | Medium | Tenant admin (deploy) | notifyClient refuses only unspecified/link-local/loopback, so webhook delivery and POST notifications/test reach RFC1918/ULA/host-own and tailnet nodes (dialed as tag:tw-mgmt) as a synchronous status/error oracle (B10) | audit-2026-12 security-mgmt | **open** (needs-decision) | TestNotifyDialPolicy (to extend) |
| H-audit-servedby | Low | Formerly-assigned host | IngestAudit accepts servedBy "now or earlier" with host-controlled ts, so a stale-assignment host writes chain-valid records about an object served elsewhere (B4, forensic ordering) | audit-2026-12 security-mgmt | **open** (needs-decision) | — |
| H-pathdecode | Info | — | roleGate decodes r.URL.Path for host /v1/hosts/{id} while tenantGate uses EscapedPath(); safe only because validHostID forbids '/' | audit-2026-12 security-mgmt | **open** | — |
| H-inflight-fair | Low | Tenant admin / MCP holder | 256 non-host in-flight slots are shared; slow requests (notifications/test ~10s) can crowd out admins (B6/B7) | audit-2026-12 security-mgmt | **open** | — |
```
