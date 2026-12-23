# Architecture decision records

One file per ADR. The design they implement is in [../RFC.md](../RFC.md).

ADR-008, ADR-016 and ADR-017 are not published here, so the numbering has gaps.
Some early ADRs (and the RFC's prototype results) cite design-phase working
files under `prototype/` and `review/`; those are not published in this
repository either. What is built, and where it differs from the RFC and these
ADRs, is in the RFC's [As built](../RFC.md#as-built-master-2026-12) section.

**New ADRs:** start from [TEMPLATE.md](TEMPLATE.md): Context, Decision,
Alternatives considered, Consequences and residual risks, and a status line
from the vocabulary below. While a decision is Proposed on a branch, name the
file and the ADR by a slug (`adr/smart-placement.md`, `ADR-smart-placement`).
Take the next free number only when merging to master, and rename the file and
replace the slug everywhere in that change (`git grep ADR-<slug>`). See
`AGENTS.md` rule 5. An ADR that needs more than about 400 lines is an options
document: keep the decision in the ADR and move the analysis to
[../notes/](../notes/) (ADR-060 is the first case).

**Statuses.** A status starts with one of: `Proposed` (on a branch; names the
branch and issue), `Accepted` (decided; says built, partly built or not built,
and where the results are), `Amended` (changed in part by a dated amendment
paragraph under the decision), `Superseded [in part] by ADR-NNN`, `Deferred`
(accepted, not built, no date), `Withdrawn` (no longer the design),
`Rejected`. A later change never rewrites a decision: it adds an amendment and
updates the status, in the file and in the row below.

`docs:TestADRIndex` checks that every row below links a file and every
numbered file has a row; that each ADR has the template's sections and a
status from the vocabulary, in the file and in its row; that an ADR dated
2026-12-12 or later also has Alternatives considered, says what is built and
stays under 400 lines; and that a draft (`<slug>.md`) is no older than 14 days
by its Date line: number it when it merges, or close it.

| ADR | Decision | Date | Status |
|---|---|---|---|
| [001](001-pivot.md) | Pivot: Tailscale-native Workers-like runtime + Durable-Objects layer | 2026-11-07 | Accepted |
| [002](002-self-hosted-oss-first.md) | Self-hosted OSS first; Headscale-compatible where feasible | 2026-11-07 | Accepted |
| [003](003-workerd-js-engine.md) | workerd as the JS engine | 2026-11-07 | Accepted |
| [004](004-node-core.md) | Node core: Go (tsnet) now, keep it swappable for tailscale-rs | 2026-11-07 | Withdrawn (2026-12-12): the Go tsnet core is the design and no seam is kept; the dependency policy is [#917](https://github.com/rosskukulinski/tailworks/issues/917) |
| [005](005-one-tailnet-node-per-workload.md) | One tailnet node per workload; multi-tailnet hosts; management plane + tenant data planes | 2026-11-07 | Accepted; as built, netd is a library in tw-hostd (ADR-063) |
| [006](006-every-object-gets-own-tailnet-identity.md) | Every object gets its own tailnet identity | 2026-11-07 | Accepted |
| [007](007-microvm-isolation-firecracker-host-side-tailscale.md) | microVM isolation (Firecracker) with a host-side "Tailscale NIC", tailvisor-style | 2026-11-07 | Amended (2026-12-12, 2026-12-13): the microVM tier is built and opt-in; the default is the process tier (ADR-023, ADR-067), decided in [ADR-069](069-default-tier.md) |
| [009](009-hybrid-design.md) | Hybrid design: B's control/security model, A's upstream alignment | 2026-11-07 | Amended (2026-12-12): facets are the per-object mechanism; cluster mode was adopted as shipped (ADR-056) |
| [010](010-behalf-delegation-node-bound-per-request.md) | On-behalf-of and delegation as node-bound, per-request, single-hop assertions; no bearer tokens | 2026-11-07 | Deferred, not built (RFC As built row "§4.6, §6") |
| [011](011-leases-conditional-writes-durable-store.md) | Leases as conditional writes on a durable store; stateless controller replicas; no Raft | 2026-11-07 | Amended (2026-12-12): what "stateless replicas" means as built is ADR-068 |
| [012](012-mvp-single-host-per-tenant-namespace.md) | MVP is single-host per tenant namespace; v1 adopts upstream workerd cluster via public hooks | 2026-11-07 | Amended (2026-11-16, 2026-12-11, 2026-12-12, 2026-12-13): the MVP shipped without the async backup, see [#38](https://github.com/rosskukulinski/tailworks/issues/38); v1 is ADR-056 and ADR-060; `tw backup` is per machine, with no fleet backup ([#905](https://github.com/rosskukulinski/tailworks/issues/905)) |
| [013](013-credentials.md) | Credentials: per-tenant WIF trust, scoped to auth keys for tailworks tags only; issuer key in KMS | 2026-11-07 | Superseded in part by ADR-042 (WIF and KMS); the scoping stands |
| [014](014-local-dev-evaluates-real-policy.md) | Local dev evaluates real policy; outbound dependencies are declared | 2026-11-07 | Accepted |
| [015](015-headscale-profile-framework-scope.md) | Headscale profile and framework scope | 2026-11-07 | Accepted |
| [018](018-use-setec-node-key-dek-custody.md) | Use setec for node-key/DEK custody; borrow thundersnap's lease + state-broker pattern; don't depend on thundersnap | 2026-11-07 | Superseded by ADR-064: file custody by default, setec optional, no per-object DEKs |
| [019](019-prototype-driven-data-plane-rules.md) | Prototype-driven data-plane rules | 2026-11-07 | Accepted |
| [020](020-operator-journey.md) | Operator journey: mgmt init, single-use host join tokens, tenant pools | 2026-11-07 | Amended (2026-12-12): join tokens and pools built; init, setec, S3 and N≥2 differ (ADR-021, ADR-042, ADR-064) |
| [021](021-all-one-homelab-mode.md) | All-in-one homelab mode: `tw up` | 2026-11-07 | Superseded in part by ADR-042 (issuer, setec, "stores no auth key"); single-process `tw up` as built |
| [022](022-agent-sdk-support-plan.md) | Agent SDK support plan; MCP is stateless | 2026-11-07 | Accepted |
| [023](023-linux-process-tier-sandbox.md) | Linux process-tier sandbox: Landlock + seccomp, no unix sockets for workloads | 2026-11-08 | Accepted; amends ADR-007 (the process tier it sandboxes is the default) |
| [024](024-microvm-privilege-model-persistent-encrypted-storage.md) | microVM privilege model and persistent encrypted storage | 2026-11-08 | Accepted |
| [025](025-node-certificates-make-spawn-lim-real.md) | Node certificates make spawn `lim` real; audit provenance; host token | 2026-11-08 | Accepted |
| [026](026-keyless-default.md) | Keyless by default: tailnet identity for every tailworks connection; WIF for minting; API keys only as an explicit fallback | 2026-11-08 | Superseded in part by ADR-042 (decision 3); decisions 1, 2 and 4 stand |
| [027](027-spec-first-rest-v1.md) | Spec-first REST v1: OpenAPI 3.1 as the source of truth, real CRUD, pagination from day one, tsnet-only transport | 2026-11-08 | Accepted |
| [028](028-database-lease-clock-hosts-fence-themselves.md) | The database is the lease clock, and hosts fence themselves for stateful namespaces | 2026-11-11 | Amended (2026-12-12): the clock is sampled and extrapolated per replica (ADR-068) |
| [029](029-public-ingress-over-funnel-through-netd.md) | Public ingress over Funnel, through netd on a stable per-workload public node; tsidp deferred | 2026-11-13 | Amended (2026-12-13): the deploy preflight's name check is name ownership (`public_name_owned`); MagicDNS de-duplication is hostd's check after the public node joins (`public_name_taken`) ([#1104](https://github.com/rosskukulinski/tailworks/issues/1104)) |
| [030](030-microvm-snapshot-restore.md) | microVM snapshot restore: one shared base per host, private guest pages, no cross-tenant page sharing, hourly base rotation | 2026-11-13 | Accepted |
| [031](031-pre-joined-node-pool.md) | Pre-joined node pool: assign an already-registered node to a new object by rename (and, if needed, retag) | 2026-11-13 | Accepted |
| [032](032-containers-code-sandboxes.md) | Containers and code sandboxes: Cloudflare's `ctx.container` on the microVM tier, one VM per container, attached to its DO, no tailnet reach by default | 2026-11-13 | Accepted |
| [033](033-smart-placement.md) | Smart placement: put a workload on the host with the best measured tailnet path to what it connects to | 2026-11-13 | Accepted |
| [034](034-worker-secrets.md) | Worker secrets: values in mgmt custody, released only to the workload's lease holder at its epoch, text bindings in workerd | 2026-11-14 | Accepted |
| [035](035-mgmt-mcp.md) | tailworks' own MCP server on mgmt, next to `/v1`: tools run the API in process, destructive tools only from a `github.com/rosskukulinski/tailworks/cap/mcp` grant naming them | 2026-11-15 | Accepted |
| [036](036-r2-buckets.md) | R2 buckets as a platform store: the index in the journal, the bytes in an operator-configured blob backend that hostd talks to | 2026-11-15 | Accepted |
| [037](037-workers-kv.md) | Workers KV: a platform store per workload behind workerd's own `kvNamespace` binding; read-your-writes per host, writes journaled in mgmt first | 2026-11-15 | Accepted |
| [038](038-d1-databases.md) | D1 databases as platform-store Durable Objects behind workerd's own D1 API, with statement journals in mgmt: the bucketless mode (with a DO bucket, ADR-060 applies) | 2026-11-15 | Amended (2026-12-13): the bucketless mode; ADR-060 Q.15 decided: `tw deploy` warns when a migration uses non-deterministic SQL and the database stays in the journal ([#915](https://github.com/rosskukulinski/tailworks/issues/915)) |
| [039](039-queues.md) | Queues: a sealed, lease-fenced broker in mgmt; hostd runs push consumers through workerd's own queue binding and `queue()` dispatch; the deploy is the grant | 2026-11-15 | Accepted |
| [040](040-workflows-approvals.md) | Workflows on workerd's built-in engine; an approval is a decision by a tailnet identity holding `github.com/rosskukulinski/tailworks/cap/approve`, checked and audited by tailworks | 2026-11-15 | Accepted |
| [041](041-upgrades-and-releases.md) | One release train, declared version skew, expand/contract store migrations, feature-gated placement, mgmt-driven upgrade runs, tested upgrades | 2026-11-15 | Accepted |
| [042](042-oauth-only-minting.md) | Mint node keys with an OAuth client only; remove the API-key and WIF mint modes | 2026-11-15 | Accepted |
| [043](043-team-tenants.md) | Several tenants per tailnet, one per team: a tenant-admin capability, a per-tenant owner tag, and per-tenant name prefixes | 2026-11-16 | Accepted |
| [044](044-platform-stores.md) | Platform-owned SQLite Durable Objects with a fenced journal in mgmt back storage bindings: the bucketless mode (with a DO bucket, ADR-060 applies) | 2026-11-15 | Amended (2026-12-13): the bucketless mode, as the decision line says; with a DO bucket ADR-060 applies ([#915](https://github.com/rosskukulinski/tailworks/issues/915)) |
| [045](045-observability.md) | Structured request logs, Prometheus metrics and OTLP traces, built from workerd tail events and tailworks' own hops | 2026-11-15 | Accepted (phase 1; phases 2 and 3 not built) |
| [046](046-deploy-rollback.md) | Deployment history and rollback as a new deploy of a stored bundle; data moves forward only, secrets are not versioned | 2026-11-15 | Accepted |
| [047](047-approval-notifications.md) | Tenant notification webhooks, starting with `approval_requested` | 2026-11-15 | Amended (2026-12-13, #878): a webhook reaches public and tailnet addresses only, unless the operator allows a network (`-webhook-allow`) |
| [048](048-deploy-preview.md) | A preview is a workload of its own next to the workload; promote deploys its bundle to the workload | 2026-11-15 | Accepted |
| [049](049-worker-internet-egress.md) | Workers have internet egress by default, from the host's network through netd's SSRF guard; `tailnet.egress.internet` turns it off or limits it, for Workers and containers alike | 2026-11-21 | Amended (2026-12-13): the default holds for `fetch()`; raw TCP to the internet is opt-in (`tailnet.egress.tcp`) and new internet flows are capped per workload ([#914](https://github.com/rosskukulinski/tailworks/issues/914)) |
| [050](050-static-assets.md) | wrangler `assets` are served by a generated router Worker in front of the app, from files in the bundle, with `_redirects`, `_headers` and assets-only projects | 2026-11-23 | Accepted |
| [051](051-pages-functions.md) | Cloudflare Pages projects (`functions/`, `_worker.js`, `_routes.json`) are compiled by `tw` onto Workers with static assets | 2026-11-23 | Accepted |
| [052](052-tcp-egress.md) | Raw TCP egress: `connect()` handlers on the platform's egress entrypoints, CONNECT tunnels to hostd authenticated in band, dialled with netd's `DialEgress` | 2026-11-23 | Amended (2026-12-13): raw TCP to the internet is opt-in per workload (`tailnet.egress.tcp`), with a per-workload cap on new internet flows and one audit record per refused flood ([#914](https://github.com/rosskukulinski/tailworks/issues/914)) |
| [053](053-service-bindings.md) | Service bindings are tailnet calls from the calling node, resolved by mgmt; same-host calls take netd's in-process hop | 2026-11-23 | Accepted |
| [054](054-exit-node-egress.md) | A host can send all internet egress through a tailnet exit node, via its own node; `tailnet.egress.via: "exit-node"` lets a workload require it | 2026-11-23 | Accepted |
| [055](055-python-workers.md) | Python Workers run in a Python worker of their own behind a generated JavaScript front; Pyodide bundles are pinned, fetched once per host and read-only to the sandbox | 2026-11-24 | Accepted |
| [056](056-do-replication.md) | Durable Object storage is replicated by workerd's cluster mode to a bucket the operator brings (opt-in); tailworks ships no object storage | 2026-11-30 | Accepted |
| [057](057-python-workflows.md) | Python Workflows: a generated JavaScript Workflow class per Python class forwards `run()` to it in `tenant-py`, so the engine and the approval guard stay on the JavaScript path (amends ADR-055) | 2026-12-10 | Accepted |
| [058](058-python-snapshots.md) | Python Workers start from a Pyodide baseline memory snapshot (no tenant data) that hostd produces under the sandbox and checks by SHA-256 before every load; a microVM gets it in its bundle, checked by guestd, when the guest image has the host's workerd build (amends ADR-055) | 2026-12-10 | Accepted |
| [059](059-python-do-node.md) | Python Durable Objects with their own node: a platform `Host_<Class>` fronts each plain Python object (admission, kill gate), a generated hook deletes its alarm and closes its WebSockets on kill, creation goes through `tailworks.py` over `TailnetApi`; egress is the workload's (amends ADR-055) | 2026-12-10 | Accepted |
| [060](060-platform-stores-off-mgmt.md) | Two modes for platform stores (KV, D1, the R2 index): with a DO bucket they live in replicated DO storage and mgmt's journal leaves their path; without one the mgmt journal stays (amends ADR-044, ADR-038) | 2026-12-10 | Accepted; built 2026-12-11 (step 3a dropped); the options analysis is in [notes](../notes/platform-stores-off-mgmt.md) |
| [061](061-tailnet-https.md) | A workload can also be served on `https://` on the tailnet (`tailnet.https`), and `request.url` says how it was reached | 2026-11-24 | Accepted; built and shipped in 0.6.0 (#402), extended to Services (#761) |
| [062](062-node-runtime.md) | The Node runtime is an opt-in host process in the process-tier sandbox with one tailnet identity per deployment, not a tier inside the microVM | 2026-12-12 | Accepted; built (record backfilled from the 2026-12 ADR review); amended 2026-12-19: the microVM tier runs Node apps too ([#972](https://github.com/rosskukulinski/tailworks/issues/972)) |
| [063](063-netd-in-hostd.md) | netd is a Go library inside tw-hostd, one registry per tenant, not a process per tenant | 2026-12-12 | Accepted; built (backfilled); shared fate is [#896](https://github.com/rosskukulinski/tailworks/issues/896) |
| [064](064-custody-default.md) | mgmt's custody is an AES-256-GCM file store by default, setec as an option; node state stays on the host and there are no per-object DEKs (supersedes ADR-018) | 2026-12-12 | Accepted; built (backfilled) |
| [065](065-locks.md) | Locks and leader election are a Durable Object pattern with fencing tokens from lease epochs, shipped as the `lock` template, not a platform service | 2026-12-12 | Accepted; built (backfilled) |
| [066](066-cron-triggers.md) | Cron triggers run on the host that serves the active deployment, at most once per minute per host, best effort; a host with a stale heartbeat starts none | 2026-12-12 | Accepted; built (backfilled) |
| [067](067-isolation-unit.md) | The workload is the unit of isolation, of the sandbox and of the identity root; the RFC's per-tenant, per-principal and per-object VM levels are not built | 2026-12-12 | Accepted; built (backfilled); the default tier is [ADR-069](069-default-tier.md) |
| [068](068-mgmt-replicas.md) | tw-mgmt replicas coordinate only through the shared store: its clock, conditional writes, intents in the change's transaction, and store leases for background work | 2026-12-12 | Accepted |
| [069](069-default-tier.md) | The process tier is the default on every host; it is a sandbox against bugs, not a boundary against hostile code, and code its owner does not trust runs on the microVM tier, chosen per workload or per tenant | 2026-12-13 | Accepted; built |
| [070](070-patched-workerd.md) | Releases ship a patched workerd, used only for replicated (cluster-mode) workloads, built and published by the fork rosskukulinski/tailworks-workerd | 2026-12-20 | Accepted; built |
| [071](071-geoip.md) | tw-hostd fills public requests' `request.cf` geolocation fields from an operator-supplied GeoIP database (`-geoip-db`); tailworks ships none | 2026-12-23 | Accepted; built |
