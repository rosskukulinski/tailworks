# ADR review: were the right decisions made?

Workstream `adrs` of the 2026-12 audit (`security/AUDIT.md`). Reviewed at
master `ae6ab507` on 2026-12-12. Question from the maintainer, verbatim:
"Also do an audit of the ADRs themselves. Have any bad design choices been
made?"

This is not a drift check (whether the code matches the ADRs; that is
`architecture.md`). It asks, for each of the 57 published decisions, whether
it was the right call, what it has cost since, and which should be revisited.

## 1. Method and scale

**What was read.** Every file in `docs/design/adr/` (001–060, with 008, 016
and 017 unpublished, plus the unnumbered draft `tailnet-https.md`), the index's
status column, the RFC's "As built (v0.2.0)" table, §11 Alternatives and §13
Open questions, and `git log` for each ADR (first commit, amendments). Evidence
for verdicts came from `security/RED-TEAM.md`, `security/LEDGER.md`,
`security/THREAT-MODEL.md`, `docs/limits.md`, `docs/security-model.md`, the
status files under `status/`, and the issue tracker (367 issues dumped and
grouped by topic; bodies read for #38, #101, #114, #161, #320, #333, #334,
#338, #339, #486, #542, #696, #697, #738).

**Evidence standard.** A verdict of `questionable` or `wrong` cites an observed
consequence: a security finding that stems from the decision, an issue, a
later ADR that had to amend it, a status file recording pain, code the
decision made necessary, or a measured limit. Where the evidence is thin the
row says "judgement call" and gives both sides.

**Scale.**

| Verdict | Meaning |
|---|---|
| `sound` | right call; consequences as stated or better |
| `sound, costly` | right call; the consequences were larger than the ADR said, and the cost is still being paid |
| `questionable` | a reasonable call whose observed consequences argue for a superseding or amending ADR |
| `wrong` | should not have been made; evidence of harm or of an unfixable property |
| `premature` | decided before it was needed or validated, then never built or reversed |
| `too late` | decided after the thing it governs had already shipped |

**Counts (57 ADRs).**

| Verdict | Count | ADRs |
|---|---|---|
| sound | 31 | 001 002 005 007 009 011 014 019 020 022 023 024 025 027 030 033 034 035 042 043 045 046 047 048 050 051 053 054 057 058 059 |
| sound, costly | 18 | 003 006 012 015 021 028 029 031 032 036 037 039 040 041 052 055 056 060 |
| questionable | 3 | 038 044 049 |
| wrong | 0 | |
| premature | 5 | 004 010 013 018 026 |
| too late | 0 | |

**ADR process quality.** Two corpora with different standards sit in one
directory.

- **The design-phase records (001–027).** All of them were first committed on
  2026-11-14 with dates of 2026-11-07/08, so they were backfilled from the
  design phase a week after the code existed (#101 found the result: "RFC and
  ADRs describe a different system from the one shipped"). Several are one
  line of Context and one of Decision with no Alternatives and no
  Consequences (002, 003, 011, 013, 014, 015, 020). Two are still `Proposed`
  after five weeks (004, 018) and nothing will ever accept them. Three were
  reversed or never built (010, 013, 026) and say so only in a status line.
  These are the records a hostile reviewer reads first, and they are the
  weakest part of the corpus.
- **The build-phase records (028–060).** These are a different quality:
  measured context, named alternatives, decisions numbered so critiques can
  cite them (060's `T.n`/`REC.n` scheme), statuses that say "built", "not
  built" and where the results are, and amendments dated and attributed.
  ADR-056 cites workerd source by file and line. ADR-030 and ADR-025 record
  a residual risk and a lesson rather than claiming victory. This is better
  ADR hygiene than most teams manage.
- **Gaps in both.** (a) Nine shipped decisions have no ADR at all (§2b).
  (b) Four early ADRs whose specifics were reversed were never amended (007,
  009, 020, 021). (c) ADR-060 at 1,862 lines is an options document with a
  decision at the end, not a decision record; the index row cannot tell a
  reader what was decided without reading §8–§9. (d) The 2026-11-15 batch
  (eleven ADRs dated that day, "Accepted 2026-11-16, built and shipped in
  v0.2.0") shows design and build in the same 48 hours; two of the three
  `questionable` verdicts below come from that batch. (e) The draft
  `tailnet-https.md` has sat unnumbered since 2026-11-24 while its branch
  (#360) is open; the rule-5 process works but has no time limit.

## 2. Verdicts, one row per ADR

Decision text is compressed to about twelve words; the ADR title has the
full wording. Evidence pointers are to files in this repository, ledger IDs
(`security/LEDGER.md`), red-team findings (`security/RED-TEAM.md`) or issues.

| ADR | Decision | Verdict | Rationale | Evidence |
|---|---|---|---|---|
| 001 | Pivot to a Tailscale-native Workers runtime with a DO layer | sound | Phase-1 measurements ruled out a node inside every foreign runtime; everything since builds on it | ADR-001 Context; `docs/COMPAT.md` upstream examples run unmodified |
| 002 | Self-hosted OSS first; Headscale where feasible | sound | Let ADR-042 drop WIF on the ground that the operator owns the secret; a hosted case remains open, not precluded | ADR-042 Context; ADR-002 status |
| 003 | workerd as the JS engine | sound, costly | The only engine with Workers/DO compatibility, but it ships without Cloudflare's hardening and every `serve` runs `--experimental` | #333, #338; ADR-056 Gap 2; `hostd/seatbelt.go:154` |
| 004 | Go tsnet core, swappable for tailscale-rs | premature | The seam never existed: non-test code imports 19 `tailscale.com` and 10 gVisor packages; still Proposed | `go.mod` pin comment; §3.17 |
| 005 | One node per workload; multi-tailnet hosts; separate mgmt plane | sound | Netmap isolation is the tenant boundary the red team could not cross | THREAT-MODEL §4.1; ADR-043 builds on it |
| 006 | Every object gets its own tailnet identity | sound, costly | The product's differentiator, measured at 2.5–4 MB per node, but it needed warm keys, a node pool, certificates and budgets; the default was wrong until #492 | #114; `status/bench-114-node-density.md`; #492; #567; #610 |
| 007 | Tenant code in Firecracker microVMs with a host-side NIC | sound | The tier is built and holds; the ADR still says tenants run in VMs although the shipped default is the process tier | RFC As built §1/§4.8 "Differs"; no amendment |
| 009 | Hybrid: B's control model, A's upstream alignment | sound | The direction held; two of four specifics were reversed (facets built, cluster mode adopted as shipped, not via public hooks) without amendment | ADR-019 rule 5; ADR-056 option A; ADR-009 "Rejected" |
| 010 | On-behalf-of as node-bound per-request assertions; no bearer tokens | premature | Never built; RFC §8 security rows and the SDK surface rested on it for weeks | RFC As built "Not built"; THREAT-MODEL §4.3; #471 |
| 011 | Leases as conditional writes; stateless replicas; no Raft | sound | The multi-replica chaos suite passes; fail-static works; the S3 variant was never needed | `e2e/multimgmt`; ADR-028 Context; RFC As built §4.9 |
| 012 | Single host per namespace now; v1 via upstream hooks | sound, costly | Right scope, but its precondition (async encrypted backup) was never built, and v1 arrived without the hooks it was gated on | #38; #101; ADR-012 amendments; #696 |
| 013 | Per-tenant WIF trust; `auth_keys` for tw tags only; issuer key in KMS | premature | WIF and KMS gone in eight days; the scoping rules survive and matter | ADR-042; ADR-013 status |
| 014 | Local dev evaluates real policy; declared dependencies | sound | `tw dev` refuses what the tailnet would and names the missing grant | ADR-014; `docs/dev-debugging.md` |
| 015 | Headscale profile; framework scope | sound, costly | A second control plane in every design since; the only place stock-client skew showed up, twice | #738; #746; `tailnet-https.md` "fails on Headscale" |
| 018 | setec custody; thundersnap lease pattern | premature | Still Proposed; the default custody is a file store and per-object DEKs were never built; the lease pattern was taken | ADR-018 status; RFC As built §4.4 |
| 019 | Prototype-driven data-plane rules | sound | Rules 1–4 are pinned by tests and the ledger; rule 5 (facets, experimental, no alarms) is a standing cost | LEDGER C17; RT-08; ADR-049 amended rule 1 |
| 020 | Operator journey: init, single-use join tokens, tenant pools | sound | Join tokens and pools built; the setec and N≥2 parts became Postgres replicas | RFC As built §10 |
| 021 | All-in-one `tw up` | sound, costly | The adoption path, but one process holds mgmt's secrets and supervises tenant code; the 10-minute target is unmeasured; the issuer and setec parts were dropped without amendment | #320 (open); `cmd/tw/up.go:403`, `:742`; #751; #832 |
| 022 | Agent SDK plan; MCP is stateless | sound | Agents SDK core runs unmodified; the Node runtime shipped as sketched (opt-in, one identity per process) | `docs/COMPAT.md`; `docs/node-tier.md` |
| 023 | Linux process-tier sandbox: Landlock + seccomp, no unix sockets | sound | Came from RT-03; the escape battery pins it; what it does not cover is now disclosed | RT-03; `attacks.TestRT08_LinuxSandboxEscapeBattery`; #333; #334 |
| 024 | microVM privilege model: root helper, fds not paths, encrypted volumes | sound | The model held through two helper hardening fixes | LEDGER H11, H16; #149; #151 |
| 025 | Node certificates make spawn `lim` real; audit provenance; host token | sound | Closed RT-01; the #331 race was fixed inside the model; "assert the outcome" lesson recorded | RT-01; #331 |
| 026 | Keyless by default; WIF for minting; API keys as fallback | premature | Decision 3 reversed in seven days (ADR-042); decisions 1, 2 and 4 are the auth model today | ADR-042 Context; ADR-026 status |
| 027 | Spec-first REST v1; pagination; tsnet-only transport | sound | One generated contract; merge pain confined to the spec | AGENTS.md rule 2; #518 |
| 028 | The database is the lease clock; hosts self-fence stateful workloads | sound, costly | Fixed skew displacement; fence timing is the largest source of flaky tests and chaos findings | #501; #572; #566; #431; #591; #595; #653; #699; #799 |
| 029 | Public ingress over Funnel on a per-workload public node; opt-in | sound, costly | Opt-in and routed through netd held under red team; the costs are certificate time, name ownership and per-request audit growth | LEDGER F6, F7, H21; RT3-10; #185; ADR-029 Context |
| 030 | Snapshot restore: one shared base, private pages, hourly rotation | sound | The residual (cloned kernel secrets) was analysed, measured and disclosed | LEDGER H24; #157; `vm.TestSnapshotKernelState` |
| 031 | Pre-joined node pool, assigned by rename | sound, costly | 7× faster create; costs idle devices that grants can see, plus two leak bugs | #567; #610; `docs/limits.md` "Pool nodes" |
| 032 | Containers: one VM per container, attached to its DO, no tailnet by default | sound, costly | What agents need, built in full; amd64-only images, cache, polyfill and exec bugs followed | #494; #476; #611; #755; #762; #770; #772 |
| 033 | Smart placement by measured tailnet path | sound | Small; it also fixed a silent tier downgrade | ADR-033 Context |
| 034 | Secrets in custody, released to the lease holder at its epoch | sound | Reuses the volume-key fence; one replica race fixed | #578; `status/worker-secrets.md` |
| 035 | mgmt's own MCP server; destructive tools only by grant | sound | Tools run the API in process; a grant names what may destroy | ADR-035 |
| 036 | R2: index journaled in mgmt, bytes in an operator blob backend | sound, costly | Works; the index is on mgmt's write path; four bugs in the index/blob split | #574; #580; #666; #348; ADR-060 REC.10 |
| 037 | KV journaled in mgmt behind workerd's kvNamespace binding | sound, costly | Read-your-writes per host works; mgmt on every put; a clock bug and a no-op bug | #568; #562; ADR-060 |
| 038 | D1 as a platform DO with statement journals in mgmt | questionable | Statement replay is inexact and runs each write twice; no compaction; superseded for bucket installs 25 days later | #38 (filed the day it landed); ADR-060 T.9, T.9a, Q.15 |
| 039 | Queues: a sealed, fenced broker in mgmt | sound, costly | The only store with no exit from mgmt yet; two at-least-once accounting bugs | #412; #431; ADR-060 REC.8 |
| 040 | Workflows on workerd's engine; approvals by tailnet identity | sound, costly | Upstream's experimental on-disk format; approvals host-local; stale instances on a move back | ADR-041 retrofit table; #565; #359; #816 |
| 041 | One release train; declared skew; expand/contract; tested upgrades | sound, costly | Arrived after four journal formats were in flight and retrofitted eight features; 14 amendments since; `e2e-upgrade` catches real bugs | ADR-041 Context; #486; #489; #98; #111 |
| 042 | Mint node keys with an OAuth client only | sound | Removed an issuer, a Funnel node and HTTPS from the critical path; right for self-hosted | ADR-042 Context |
| 043 | Several tenants per tailnet: tenant admins, owner tags, name prefixes | sound | Closed a cross-tenant tag-minting hole the day after v0.2.0; "never narrow a capability by adding a field" | ADR-043 Context; `status/explain-tailnet-multi-tenancy-team-workloads.md` |
| 044 | Platform stores: SQLite DOs with a fenced journal in mgmt | questionable | Put the control plane on the tenant write path, which the maintainer rejected on principle; mgmt opens tenant plaintext in admin paths | #38; `status/design-38-stores-off-mgmt.md`; ADR-060 |
| 045 | Logs, metrics and traces from workerd tail events | sound | Phase 1 shipped; phases 2–3 honestly marked not built | ADR-045 status |
| 046 | Rollback as a new deploy of a stored bundle; data forward only | sound | Simple model; one history race fixed | #563 |
| 047 | Tenant webhooks, starting with `approval_requested` | sound | Small and additive | ADR-047 |
| 048 | A preview is a workload of its own; promote deploys its bundle | sound | Reuses every existing path; the node cost is documented | `docs/limits.md` "Previews" |
| 049 | Internet egress on by default from the host's address | questionable | Reversed a measured rule (019 rule 1) for compatibility; the operator's address takes the blame; no rate cap; the rejected exit-node option was added two days later | #339; #333; THREAT-MODEL B11; ADR-054; `docs/limits.md` "Limits that don't exist" |
| 050 | Static assets via a generated router Worker | sound | Compatibility feature, contained | ADR-050 |
| 051 | Pages projects compiled onto Workers with assets | sound | Compatibility feature, contained | ADR-051 |
| 052 | Raw TCP egress: CONNECT tunnels to hostd, dialled by netd | sound, costly | The mechanism is sound (in-band auth, netd dial); with 049's default it opened any port from the host's address until review | #339; LEDGER H-egress-abuse, C-egress-port25 |
| 053 | Service bindings are tailnet calls from the calling node | sound | The right trust model; the wire header was tenant-settable until review | #347; LEDGER H-binding-wire |
| 054 | Exit-node egress per host, or required per workload | sound | The option 049 rejected, delivered as an option | ADR-054 status |
| 055 | Python Workers behind a generated JS front; pinned Pyodide | sound, costly | The shape held; decisions 3, 4, 7 and the "no snapshots" consequence were each reversed within 16 days | ADR-057; ADR-058; ADR-059 |
| 056 | Replicate DO storage with workerd's cluster mode to an operator bucket | sound, costly | Adopt-not-fork was right; it inherits OPS-1, an experimental mode, no per-tenant encryption and a macOS sync cost | #696; #697; #695; ADR-056 Gaps |
| 057 | Python Workflows via a generated JS Workflow class | sound | Keeps the engine and the approval guard on the JS path | ADR-057 |
| 058 | Pyodide baseline snapshots, produced under the sandbox, digest-checked | sound | Treats workerd's missing integrity check as hostd's job | ADR-058 |
| 059 | Python DOs with a node, fronted by a platform `Host_<Class>` | sound | Guards outside the class, sized by a spike | ADR-059 |
| 060 | Two modes: replicated stores with a bucket, the mgmt journal without | sound, costly | Takes mgmt off the path where it can; leaves two durability stories and gives up at-rest encryption and crypto-shred for replicated stores | ADR-060 Q.17, Q.18, REC.10, REC.16a |

### 2b. Shipped decisions with no ADR

These are design choices a reviewer will ask about and will not find a
record for. None is hidden (the RFC's as-built table or a user doc states
the behaviour), but none has the alternatives or the consequences written
down.

1. **The default isolation tier is the process tier.** ADR-007 says tenant
   code runs in microVMs; the RFC's as-built table marks that "Differs";
   ADR-023 decides the sandbox, not the default. The removed `-default-tier`
   flag (#530) was explicitly "not an isolation floor". This is the single
   most consequential undocumented decision (§3.4).
2. **The Node runtime runs on the host.** ADR-022 sketched "an opt-in Node
   process tier inside the microVM". It shipped as a sandboxed host process
   (`docs/node-tier.md`), and RT-08 rated its egress containment High
   because raw sockets bypass ADR-019. No ADR weighed that.
3. **netd is a library inside tw-hostd**, not a process per tenant (RFC §4.1
   "Differs"). One process therefore holds every tenant's node keys on a
   host. THREAT-MODEL B4 accepts it ("a host is trusted for its leases");
   no ADR does.
4. **Custody's default is an AES-GCM file store.** ADR-018 (setec) is still
   Proposed; the thing that shipped has no record.
5. **Locks** (`docs/locks.md`, fencing tokens from lease epochs) cite
   ADR-006/011/028 but have no decision of their own.
6. **Cron triggers** (`docs/cron-triggers.md`) cite no ADR; #566 (overlap
   after a takeover) is the kind of consequence an ADR would have listed.
7. **`tailscale.com` is pinned to a main commit, not a release**, for the
   reason given in a `go.mod` comment. It has broken stock-client
   interoperability twice (#746, #738, the latter open and `needs-decision`).
8. **The unit of isolation is the workload**; the RFC's `isolation: tenant |
   principal | object` levels were dropped (as-built "Not built").
9. **The workload is also the unit of the sandbox and of the identity
   root**: the platform wrapper holding `MAC_KEY` shares a process with
   every object of the workload (#333). This follows from 1 and 3 but is
   stated nowhere as a decision.

## 3. Deep dives

Each dive: the decision, the alternatives it weighed (and the ones it did
not), what has happened since with evidence, the verdict, and, where the
verdict is not `sound`, the thesis of the superseding or amending ADR, the
cost of making the change, and what to do meanwhile.

### 3.1 ADR-005/006 (+031): one tailnet node per object

**Decision.** Each workload is a node in its owner's tailnet (005), and each
Durable Object instance in a class that opts in is a node of its own, with
its own MagicDNS name, tags, grants and flow-log entries (006). ADR-031 adds
a pre-joined pool so a new object's node is ready in about 0.2 s instead of
1.3–4 s.

**Alternatives.** ADR-006 recorded none when written. The 2026-11-21
amendment (forced by #114) lists three: one node per workload with
application-level attribution (what `"node": false` ships), Tailscale
Services (a destination, not a source; not on Headscale), and per-class
opt-in (what was built). Not weighed anywhere: a node per *host* per tenant
with attribution in a signed header (the thing ADR-010 would have been), or
a hard cap on objects-with-nodes per tenant chosen from the measurements
rather than from a default.

**What happened.** The bet drove most of the control plane's complexity:
the registration throttle (AIMD), the warm-key pool (H25, #158), the
pre-joined node pool (ADR-031), node certificates (ADR-025, because a child
node needed its `lim` bound), the per-tenant object quota, the device-budget
doc (#321), and capacity derivation (`hostd/capacitynodes.go`). The measured
cost is 2.5 MB idle and 4 MB under load per node when objects see only their
callers, O(N²) with mutual visibility (500 mesh nodes did not finish on
Linux), and 50 registrations in 2.6–6.3 s against production control
(`status/bench-114-node-density.md`, `docs/limits.md`). Minting and pools
have produced a steady trickle of bugs: #137, #222, #248, #417 (warm keys),
#567, #610 (pool nodes left behind), #684 (rejoin without re-confirming).
The original default was wrong: until #492 (2026-11-25), any
`tailworks.jsonc` turned every unlisted class into a facet with no node,
which changed DO semantics and storage (facets lose alarms, ADR-019 rule 5).
#114 is still open and `needs-decision` on parking and `gcAfter`.

**Verdict: sound, costly.** It is the only option where the tailnet itself
sees the object, which is the product. The costs are real, measured and
mostly paid; the one that is not is the operator's Tailscale device budget,
which tailworks can count but not enforce. **Judgement call** on the default:
per-class opt-in with `"node": false` as the default was the right landing,
and it took 18 days to get there.

**Meanwhile.** Close #114 by deciding parking/`gcAfter` (recommend: drop
parking; a node per live object is the model, and `ttl` plus `tw kill` are
the controls) and say so in the RFC as-built table.

### 3.2 ADR-011/028: leases as conditional writes, the database as the clock, no Raft

**Decision.** Leases are rows with an epoch, acquired and renewed by
conditional writes on SQLite or Postgres; mgmt replicas are stateless; when
the store is unreachable, placement freezes (011). All time-based ownership
decisions use the store's clock inside the statement; hosts fence stateful
workloads themselves after 30 s without a heartbeat, under a 45 s lease
(028).

**Alternatives.** 011 rejected per-region Raft (quorum loss takes out every
tenant) and chose a store it does not run. 028 weighed "9 s for every
workload" (what was shipped before) against fencing only stateful
namespaces. Not weighed: a lease TTL and fence tuned per workload, or
leases on the bucket once ADR-056 made a bucket available (ADR-060 Q.7 asks
this and REC.15 keeps the fence).

**What happened.** The model works: the multi-replica suite
(`e2e/multimgmt`, scenarios S1–S10) and the Jepsen-style data-plane loops
(#415 and children) found races but no split-brain write. What they found
is the price of a self-fence with a 30 s window: a host resuming from a
stall acts after the takeover before its heartbeat revokes it (#501), a
fenced workload keeps serving open WebSockets for up to 3 s (#572), cron
runs overlap across a takeover (#566), a queue hand-back from a host that
just lost the lease is refused and the batch is counted as an attempt
(#431). Fence timing is also the leading cause of flaky tests on loaded
runners: #591, #595 (FenceAfter 1 s in tests), #653, #699, #709, #799,
#541, #661, #675 (no_host liveness). ADR-056 adds a second clock assumption
(workerd's node lease uses wall clocks, exits at 2 s offset from the bucket).

**Verdict: sound, costly.** No Raft was right for a self-hosted product.
The cost is that every stateful workload loses 30 s of availability in any
mgmt outage and that the fence has to be re-derived for each new state
holder (locks, queues, cron, cluster mode). The ADR's consequences said the
first; the second is only visible in the issue tracker.

**Meanwhile.** AGENTS.md's "Tests and time" section already answers the
flakiness. The open design question is ADR-060 Q.7: whether a replicated
workload with no tenant DO classes needs the fence at all. REC.15 says no
change; that should be re-asked once the bucket is the common case.

### 3.3 ADR-012 → 056 → 060: single host, then replication, then stores

**Decision.** 012 (2026-11-07): the MVP runs each namespace on one host with
stock DO storage "with async encrypted backup", and v1 adopts workerd's
cluster mode only after upstream ships three hooks (ownership-change event,
degrade-instead-of-exit, re-homing). 056 (2026-11-30): adopt cluster mode
as shipped, opt-in, to a bucket the operator brings; tailworks ships no
object storage. 060 (2026-12-10): where that bucket exists, KV and D1 move
into replicated DO storage and mgmt's journal drops off their path; without
one the journal stays.

**Alternatives.** 056 rated five hook options for stability and chose the
config-level one (A) over a carried patch (B), an upstream public hook (C),
a WAL tailer (D) and SQLite hooks (E). 060 weighed nine options (A–I) across
four critique rounds; B (a host-written log in the object store) remains on
record for a bucketless multi-host install. Not weighed in 012: shipping
*without* backup, which is what happened.

**What happened.** The async backup was never built. From v0.2.0 to v0.5.x,
and today on any install without a bucket, a lost host loses its namespaces'
DO state since the last `tw backup` (ADR-012 amendment 2026-11-16; #101
called this out as the design docs describing a different system). v1
arrived without any of the three upstream hooks, so it inherits exactly the
OPS-1 that 012 said v1 must wait for: a bucket stall of about 11 s exits
the whole workerd, stateless Worker included (#696, measured), which
breaks ADR-028's "stateless keeps serving"; a crash makes objects wait out
a 20 s node lease (#697); frames are unencrypted and rely on the bucket's
server-side encryption (Gap 4, Q.17); deleting a store no longer
crypto-shreds (Q.18); on macOS the replicated path pays `F_FULLFSYNC` per
commit and caps an object at about 150 commits/s (#695). 060 was accepted
and mostly built in two days, with its own loose ends: a 7-day retired
journal in mgmt (REC.16a), a downgrade guard that raises `MinBinary`
(REC.17), and the R2 index still journaled until step 5a.

**Verdict: 012 sound, costly; 056 sound, costly; 060 sound, costly.**
Adopting rather than forking workerd was right (the no-upstream-PRs
constraint and the weekly churn in `server/cluster` make B untenable). The
cost is dependence on an experimental mode whose failure semantics are
process-wide. The honest statement of the system today is "two durability
stories": with a bucket, RPO 0 and automatic failover for stateful
workloads; without one, host-local disk and manual backup. The docs say so
(`INSTALL.md` "What is durable where"). The ADRs say so only in amendments.

**Right then, under-delivered.** 012's "with async encrypted backup" was a
promise the MVP shipped without. The amendment is honest; a reader of the
original decision line is still misled.

**Meanwhile.** #696 is the fix that restores ADR-028's promise under
replication and should be prioritised over new store work. Record in
ADR-012's decision line (not only the amendment) that the MVP shipped
without backup.

### 3.4 Process tier as the default, and what "don't run code you don't trust" means for an agent platform

**Decision.** There is none on record. ADR-007 (2026-11-07) says tenant code
runs in Firecracker microVMs. ADR-023 (2026-11-08) decides how the
*process* tier is sandboxed on Linux (Landlock + seccomp) and makes the
sandbox on by default. Somewhere between them the default tier became the
process tier, on both platforms; the RFC's as-built table records it as
"Differs" and `docs/security-model.md:70` states the consequence: "The
process tier is not a VM boundary. Don't run code you don't trust on it."

**Alternatives not weighed anywhere.** microVM by default where KVM or
Virtualization.framework is present, process tier only where neither is;
a per-workload `"trusted": false` that forces the microVM tier (the RFC's
`isolation` levels, dropped); process tier default with a second workerd
process per *object class* for classes that call out (would isolate
`MAC_KEY` from tenant isolates).

**What happened.** The review against Cloudflare's threat models
(2026-11-23) found what the default costs: the shipped workerd does not
freeze `Date.now()` and offers `SharedArrayBuffer`, so an isolate has
timers (#333); the platform wrapper that holds the egress MAC root and the
caller seal shares the process with every tenant isolate of the workload,
so per-object attribution inside a workload "holds against code, not
against a speculative read" (THREAT-MODEL §5); nothing checks the host's
SMT, KSM or kernel mitigations (#334); the shipped workerd builds have no
V8 sandbox (recorded in `docs/security-model.md`, "The V8 sandbox in the
shipped workerd", checked 2026-11-24) and V8 fixes reach a host in weeks,
not hours (#338). All three were closed by disclosure in
`docs/security-model.md` ("Side channels inside a workload", "Side
channels"), which is the right first step. The flagship use case is agents,
whose code is partly written by a model and whose inputs are hostile by
construction (prompt injection); the README's demo is "an agent is killed
and leaves the tailnet". So the platform's default tier runs code the docs
say not to trust, for a use case where the code cannot be trusted.

**Verdict: questionable, and undocumented.** Judgement call. For: Cloudflare
runs the same engine for untrusted code and treats processes as the
fallback; a VM per workload costs ~100–500 MB and KVM, which a macOS
laptop or a cheap VPS lacks; the sandbox stopped RT-03 and the escape
battery holds. Against: Cloudflare's hardening (frozen clock, V8 sandbox,
MPK, dynamic process isolation, hour-scale patching) is what makes
isolates acceptable, and none of it ships here; the operator is told to
trust the code on a platform whose point is running agents. The decision
may well be right as a default for `tw up` on a laptop. It is wrong that it
has no ADR, no stated alternatives, and no answer to "what should an
operator do who does not trust the code".

**Superseding ADR thesis (`ADR-069` (drafted as ADR-069)).** "The process tier is the
default because it runs everywhere; it is a sandbox against bugs, not a
boundary against hostile code. A workload that runs code its owner does not
trust (generated code, a shared agent, a public route that reaches a DO)
declares `"tier": "microvm"`, and a host without that tier refuses it
(`tier_unavailable`, as today). `tw deploy` warns when an agent template
or a public route is deployed to the process tier on a multi-tenant host.
The host's side-channel posture is a `tw doctor` check (#334 option 1) and
a placement input for multi-tenant hosts."

**Cost.** Documentation and a doctor check: small. Making microVM the
default where available: a release note and a measured cold-start
regression (0.6 s cold, 28–100 ms from the snapshot pool, ADR-030).

**Meanwhile.** The disclosure stands. Record the decision.

### 3.5 ADR-026 → ADR-042: keyless by default, WIF, then OAuth only

**Decision.** 026 (2026-11-08): tailnet identity for every connection (WhoIs
for CLI and hosts; `tw link`), WIF as the default mint mode with an OIDC
issuer served over Funnel, API keys as a labelled fallback. 042
(2026-11-15): mint with an OAuth client only; remove WIF and API-key modes.

**Alternatives.** 042 lists all three modes with their costs; 026 listed
none beyond "no API key". Not weighed in 026: that WIF's only advantage (no
secret exists) applies to the hosted case that ADR-002 had already deferred.

**What happened.** WIF was built (issuer node, Funnel, HTTPS certificates
for the issuer name, a shared signing key in custody, a console step per
tenant, an e2e suite) and removed seven days later. 042's Context is the
best argument in the corpus for why: three onboarding paths, three branches
in `tw up`/`tw doctor`/the broker, and failure modes of its own. ADR-021's
"Funnel-served issuer" and "it stores no auth key" are now false and
unamended.

**Verdict: 026 decisions 1, 2, 4 sound; decision 3 premature; 042 sound.**
A week's build cost. The lesson for the process is that 026 was decided
from a principle ("we shouldn't have to use an API key") without pricing
the mechanism, and 042 priced it.

**Meanwhile.** Amend ADR-021 (issuer, setec, "stores no auth key") to point
at 042; the OAuth client secret is an auth key equivalent and the docs
should say where it lives (they do: a 0600 file).

### 3.6 ADR-010/025: on-behalf-of assertions and node certificates

**Decision.** 010: on-behalf-of and delegation are node-bound, per-request,
single-hop signed assertions with a 60 s TTL and an `act` chain; no bearer
tokens; sub-agent narrowing is network-enforced first. 025: mgmt signs a
node certificate `{tenant, objectID, stableNodeID, tags, lim, parent, root,
exp}` at `ready`; receivers compute `CapMap ∩ lim` and fail closed.

**Alternatives.** 010 rejected Biscuit (re-bindable, little uptake) and
fixed-per-object OBO. 025 came from RT-01 (spawn `lim` was cosmetic).

**What happened.** The certificate half is one of the clearest wins in the
record: RT-01 was fixed and verified live, and the #331 race (a node sends
before its certificate exists) was closed inside the model with
`identity_pending`. The assertion half was never built. The RFC's as-built
table says so, THREAT-MODEL §4.3 says so, and #471 hid the unbuilt SDK
surface (`actingFor`, `chain`, `forward`). For three weeks the RFC's §8
security table listed mechanisms (assertion `jti` cache, per-object DEKs,
30-day key rotation) that did not exist (#101).

**Verdict: 025 sound; 010 premature.** 010 answered a question the product
had not yet asked (who is the human behind this agent call), with a
mechanism that was never scheduled. Nothing shipped depends on it, and the
network-enforced narrowing it put first is what was built.

**Meanwhile.** Mark 010 "Deferred: not built; see RFC as-built §4.6" in the
index. When the question returns (MCP servers used by hosted clients over
public ingress, ADR-029's tsidp deferral), write a new ADR rather than
reviving this one: the caller model has changed (WhoIs seals, service
bindings, public requests with no identity).

### 3.7 ADR-029: public ingress over Funnel, through netd, opt-in

**Decision.** Public routes are declared per path prefix and need an
operator allow; each public workload gets one extra node named after the
workload, run by the lease holder, on which netd listens with Funnel and
delivers in-process; no new gateway component; tsidp deferred.

**Alternatives.** The ADR weighed a gateway component (rejected: a new
single point) and `"public": true` (rejected: write `/*` out). It verified
Funnel's constraints from source. It did not weigh rate limiting the audit
itself, and noted (its own Context) that a chatty public workload could
write millions of audit records a day.

**What happened.** The opt-in and the netd path held: the red team's
public-ingress findings were all at the edges and all fixed (two tenants
claiming one name, F7; one address exhausting a workload's connections, F6;
double-decoded paths, H21/#154; control bytes in names, #185; the name
squat RT3-10). A public request cannot mint a node (I2/F4) and
`getCaller()` throws on one (C14). The costs are the ones the ADR listed:
76–107 s to the first fetch for a new name, Let's Encrypt limits (#790,
#831 in the test suites), and public DNS lag. Rolled-up refusals (C03)
bound the audit growth from floods; per-request records for legitimate
traffic are still unbounded.

**Verdict: sound, costly.** This is a case where tailworks' own model
(tailnet-first, public as an exception) beat Cloudflare parity (public by
default), and the record shows it. The ADR's "Implementation notes" section
is the model for recording where a build diverged.

**Meanwhile.** Decide whether per-request public audit records should be
sampled above a rate, in the same place as the egress rate cap (§3.10).

### 3.8 ADR-034: worker secrets in custody, released at the epoch

**Decision.** Secret values live in mgmt's custody store, one entry per
workload, sealed; they are released only to the host that holds the
workload's lease at the stated epoch (`409 lease_lost` otherwise), and
reach workerd as text bindings.

**Alternatives.** The ADR considered the microVM-tier volume as the home and
refused it (secrets must work on the process tier). Not weighed: a
per-workload data key released at the epoch with the sealed blob stored
with the deployment (which would keep plaintext out of mgmt's process; the
same question ADR-060 X.3 later asked for stores).

**What happened.** Shipped in v0.2.0 and stable. One bug: concurrent puts
through two replicas lost an acknowledged write (#578), an implementation
race, fixed. The documented trust statement is that the mgmt operator holds
every credential, which the design accepts.

**Verdict: sound.** Right scope, right fence, right limits (Cloudflare's
128 × 5 KiB). It inherits ADR-021's cost: on `tw up`, the process that
holds the custody key also supervises tenant code.

### 3.9 ADR-036–039, 044: platform stores journaled in mgmt

**Decision.** 044 (2026-11-15): every storage binding (KV, D1, R2's index,
and Queues as a broker) is a platform-owned SQLite DO in the workload's
workerd whose writes are appended first to a sealed, lease-fenced journal
in mgmt; a host rebuilds the store by replaying the journal. 036–039 are
the four kinds on that substrate. 038 journals D1 as SQL statements plus
parameters.

**Alternatives.** 044's Context lists what was needed (off-host copy,
fencing, encryption, a binding tenants cannot repoint) and why mgmt had all
four already. It did not weigh the object store that multi-host installs
already had for R2 bytes (ADR-060 option B), nor host-local storage with
export (the microVM tier's model), nor row-level capture. #38, filed by the
implementing agent the same day D1 landed ("so the architecture can be
reviewed later with a clear head"), lists five alternatives; the maintainer
answered: "I do not think the control plane should be on the write path for
tenant data at all."

**What happened.** The stores shipped in v0.2.0 with RPO 0 across moves,
which plain DOs did not have until ADR-056. The costs #38 predicted all
materialised: every write waits on mgmt (the fail-static read path and the
circuit breaker came later); mgmt's database holds sealed tenant data up to
1 GiB per D1 database with no compaction; statement replay is inexact
(`random()`, `datetime('now')`, `CURRENT_TIMESTAMP` re-evaluate; ADR-060
T.9a: replicas of one D1 hold different values) and every D1 write runs
twice; a tenant's store usage cannot be capped (#120). The design review
(`status/design-38-stores-off-mgmt.md`) found that mgmt's own process opens
tenant plaintext in `tw kv key get/list` and `tw r2 object list` (ADR-060
REC.3b) and that `fenceStore` ran before, not inside, the append
transaction. The bug list is modest but all in the journal/apply seam:
#562 (a no-op write acknowledged from a stale copy), #568 (KV TTL on the
Worker's clock), #574, #580, #666 (R2 index/blob split), #412, #431
(queue accounting), #106 (replay skipped failing entries and marked the
database synced). ADR-060 undid the design for installs with a bucket 25
days later, at a cost of 1,862 lines of options analysis and a two-mode
system.

**Verdict: 044 questionable; 038 questionable; 036, 037, 039 sound, costly.**
Right then as a way to ship four bindings in a week on a substrate that
existed; wrong as the long-term shape, and the maintainer said so. 038 is
the closest thing in the corpus to `wrong`: statement journaling has a
correctness hole (non-deterministic SQL diverges on rebuild) that is still
shipped for bucketless installs and is still an open question (Q.15:
refuse, warn or document).

**Superseding ADR thesis.** ADR-060 is it. What remains is to (a) decide
Q.15 for the journaled mode (recommend: warn at deploy when a D1 schema
uses non-deterministic defaults and the install has no bucket, and
document that a rebuild re-evaluates them), (b) finish step 5a (the R2
index), and (c) say in 044's and 038's decision lines, not only in an
"Amended by" note, that this is now the bucketless mode.

**Cost.** Already being paid.

**Meanwhile.** ADR-060's V.9 (journaled vs replicated write latency on the
same bucket) should be published in `docs/limits.md` so operators can
choose.

### 3.10 ADR-049/052/054: internet egress on by default, raw TCP to any port, exit nodes

**Decision.** 049 (2026-11-21): Workers, Node apps and objects have internet
egress on by default, leaving from the host's own network through netd's
SSRF guard, never as a tailnet identity; `tailnet.egress.internet` turns it
off or narrows it to a list. 052 (2026-11-23): `connect()`, `node:net` and
CONNECT tunnels reach the internet through the same path. 054 (2026-11-23):
a host can route all internet egress through a tailnet exit node, and a
workload can require it.

**Alternatives.** 049 rejected an exit node per workload (traffic would leave
as the object's identity; every tailnet would need one; the SSRF guard
would move) and a platform gateway. It states honestly that "the default
trust boundary moves". It reversed ADR-019 rule 1, which had been measured
at the prototype ("example.com was reached from the host IP", so netd must
"send internet egress only via an exit node or Aperture"). It did not weigh
a rate cap, a port policy, or keeping raw TCP opt-in while HTTP stays on;
the review against Cloudflare's threat models raised all three (#339) two
days after 052.

**What happened.** The maintainer set the direction on #161 (on by default,
with a switch) and the ADR recorded it. The SSRF guard is one of the
strongest pieces in the ledger (C-161: never loopback, private, link-local,
metadata, CGNAT or host addresses, including through a DNS answer). What
the default costs is on record in #339 (ledger `H-egress-abuse`,
Low/Medium, "disclosed"): a prompt-injected agent can use the operator's
address to send mail, scan or stuff credentials; the destination cannot
tell tenants on a host apart (THREAT-MODEL B11); nothing caps new flows per
workload (`docs/limits.md`, "Limits that don't exist"); each TCP attempt is
an audit record. Of #339's four options the coordinator took the port
policy (TCP 25 refused by default, C-egress-port25) and deferred the rate
cap and a separate TCP opt-in. #333 adds that internet egress on by default
is what gives an isolate the remote timer a Spectre attack needs. The
product's own container decision (ADR-032 D4) went the other way, following
Cloudflare: a container has no internet unless `enableInternet` is set. So
a Worker and the container it drives have opposite defaults.

**Verdict: 049 questionable; 052 sound, costly; 054 sound.** Judgement call.
For the default: Cloudflare Workers reach the internet, and the compat suite
(upstream examples run unmodified) is the adoption story; an off switch and
an allowlist exist; the audit trail exists. Against: it reverses a measured
rule for a non-security reason; it costs the operator their address's
reputation for any tenant's agent; the rate cap that would bound the abuse
is still "none"; and the raw-TCP extension widened it to every port before
anyone asked. The cost has not yet materialised as an incident; it has
materialised as a Low/Medium ledger row that cannot be closed without a
design.

**Superseding ADR thesis (`ADR-egress-abuse-policy`, #339 options 2 and
3).** "HTTP(S) `fetch()` to the internet stays on by default (compatibility).
Raw TCP to the internet (`connect()`, `node:net`, CONNECT) is off by
default and on per workload through `tailnet.egress.internet` entries that
name ports (the syntax exists since ADR-052 §6). Every workload has a
token bucket on new internet flows (`fetch()` and TCP alike) with a typed
refusal and one rolled-up audit record per refused flood, as public
ingress has (C03); the default is generous and operator-settable. The
Worker and container defaults are stated side by side in
`docs/security-model.md`." Rejected alternative to record: switching
the Worker default to off (breaks the compat suite's premise).

**Cost.** A `netd` token bucket, a schema default change for TCP (a
Breaking note; `make e2e-compat` to confirm no upstream example uses raw
TCP to the internet by default), docs. Medium.

**Meanwhile.** The port-25 policy and the disclosure stand; the ledger row
stays open as "disclosed".

### 3.11 ADR-053: service bindings as tailnet calls from the calling node

**Decision.** A service binding is a `fetch()` or RPC to another workload of
the same tenant, resolved by mgmt, sent over the tailnet as the calling
node, with same-host calls taking netd's in-process hop.

**Alternatives.** Not stated in the index row; the ADR weighed an in-process
service binding (would skip netd's policy) and a mgmt relay (a hop and a
single point).

**What happened.** The trust model is right: the callee sees a WireGuard
identity it can grant to, and a kill resets the flow. The fresh-eyes pass
of 2026-11-23 found that the wire header carrying the binding target was
tenant-settable, so a plain `fetch()` could reach a callee's named
entrypoint without a declared binding (#347, `H-binding-wire`, fixed for
HTTP; the raw-socket residual is documented in ADR-053 §8).

**Verdict: sound.** The finding was in the wire format, not the model, and
the model made it a Low.

### 3.12 ADR-021: all-in-one `tw up`

**Decision.** `tw up` runs mgmt and a host on one machine, bootstrapping from
the machine's existing Tailscale login, with SQLite leases, and a success
metric of install to first private fetch in ≤10 minutes.

**Alternatives.** The ADR weighed only the heavy self-hosted stack it was
escaping. It did not weigh two processes on one machine (mgmt and hostd as
separate daemons with the socket between them), which would have cost a
host node and gained a process boundary between mgmt's secrets and the
workload supervisor.

**What happened.** `tw up` is the product's front door and the demo path.
It runs mgmt and the host agent in a single process (`cmd/tw/up.go:742`
prints "embedded in tw-mgmt (single process)"); `--separate-host` exists
but needs a fresh state directory (`up.go:403`). So on the default install
the process that holds the custody key, the OAuth client secret and the
audit signing key also runs netd for every tenant and supervises workerd
processes. ADR-021's design (setec in homelab mode, a Funnel-served issuer,
"stores no auth key") was overtaken by ADR-042 and never amended. The
10-minute metric has never been measured (#320, open, `pre-launch`): the
quick start is six steps with two console pastes. Twenty-six issues touch
`tw up` or its supervisor (#751 joined hosts take no fleet upgrades, #832
launchd after `tw down`, #485 install under a running `tw up`).

**Verdict: sound, costly.** The adoption decision was right and the metric
is the right one. The costs are a blast radius (a workload-supervisor bug
is a mgmt bug) that is acceptable only while operator = tenant, which
ADR-043 (several tenants per tailnet) quietly changed, and a decision record
that describes a stack that no longer exists.

**Meanwhile.** Amend 021 for 042. Measure #320. The process-boundary
question belongs to the `processes` workstream; the ADR should at least
state that `tw up` is single-process and that multi-tenant installs should
use `--separate-host` or `tw host add`.

### 3.13 ADR-041: one release train, declared skew, expand/contract, tested upgrades

**Decision.** Every artifact shares one version; each contract (REST, push,
vsock, helper, bundle, schema, formats, CLI JSON, workerd pin) has its own
version carrier and rule; migrations are numbered, expand-only in N,
contract in N+1 with a downgrade guard; features gate placement; `tw
upgrade` plans, backs up, installs, health-checks and rolls back; releases
are signed and release notes come from fragments.

**Alternatives.** Component versioning (rejected: one train). A read-only
mode for a binary that finds unknown migrations (dropped during drafting
for the min-version rule; the ADR records why).

**What happened.** The ADR's own Context is the indictment of the timing:
no binary but `tw` had a version, no skew detection, `migrate()` was a
hand-kept list, four journal formats "which are permanent" were in flight,
and it had to retrofit eight merged features. It then became the most
amended ADR (14 commits, 581 lines): CLI respelling (#486), daemon flag
removal (#489), the npm guest package (#759), a deprecation exception
(#520). Its tests have earned their keep: `e2e-upgrade` and `install-test`
caught the unverified-signature path (#98), the health gate counting
already-failed deployments (#63), the prerelease suffix (#711) and the
missing single-machine test (#111). Not built: the root helper updater
(open question 1 touches ADR-024's privilege model), the microVM upgrade
gate, attestation verification.

**Verdict: sound, costly.** Nearly `too late`: it landed on 2026-11-15, the
same day as the four store ADRs whose formats it had to freeze, and before
v0.2.0 shipped, so no user paid for the delay. The cost is the amendment
churn, which is the ADR being used as a living contract. That is a good use
of an ADR; it would be better as a short decision record plus a
`docs/contracts/` page for the table in §2.

### 3.14 ADR-043: several tenants per tailnet

**Decision.** A tenant-admin capability scoped to tenants, a per-tenant owner
tag that must differ for a second tenant on one tailnet, and per-tenant name
prefixes; the principle "never narrow an existing capability by adding a
field".

**Alternatives.** The ADR weighed keeping tenant = tailnet (the RFC's model)
and rejected it because nothing enforced it and teams want one tailnet.

**What happened.** Its Context found a real hole in v0.2.0: every tenant's
OAuth client was scoped to `tag:tw` and `tagOwners` made `tag:tw` own every
workload tag, so if two tenants shared a tailnet either client could mint
the other's tags. It was closed the next day. The design added complexity
(owner tags, `409 shared_owner_tag`, preflight `accessWarnings`), and the
team/tenant topic has 24 issues, mostly features (#538 per-tenant client
secret, #107 `tenant rm` leftovers).

**Verdict: sound.** Timing was close to `too late` and the ADR says so.

### 3.15 ADR-055/057/058/059: the Python stack, four ADRs in sixteen days

**Decision.** 055 (2026-11-24): a Python Worker runs in a second worker
behind a generated JS front; Python DOs are internal; no `ctx.tailnet` in
Python; pinned Pyodide bundles fetched once per host; no memory snapshots.
057, 058, 059 (all 2026-12-10) amend 055: Workflows via a generated JS
class; baseline and dedicated snapshots produced by hostd under the sandbox
and digest-checked; Python DOs with their own node via a platform
`Host_<Class>`.

**Alternatives.** 055 lists four rejected shapes (a Python shim, no wrapper,
letting workerd download Pyodide, shipping bundles in the tarball). Each
amendment came from a spike against the pinned workerd (059 measured the
pieces; 058 verified the snapshot switches and found that workerd checks
neither ownership nor integrity of a snapshot, so hostd does).

**What happened.** Three of 055's ten decisions and one of its stated
consequences were reversed within sixteen days, each by its own ADR. That
is the process working (a spike per question, a decision per spike) but it
also shows 055 closing questions it had not tested ("no memory snapshots:
the sandbox gives workerd no writable place" was a sandbox-config fact, not
a design fact). Seven issues; the flaky `TestPythonWorker` (#428) was a
startup bound.

**Verdict: 055 sound, costly; 057, 058, 059 sound.** 058 deserves a mention:
it treated an upstream gap (no snapshot integrity check) as a hostd
responsibility rather than as acceptable, which is the right instinct for a
platform that ships someone else's engine.

### 3.16 ADR-032: containers in microVMs, one VM per container

**Decision.** Cloudflare's `ctx.container` on the microVM tier: one VM per
container attached to its DO, no tailnet reach by default, internet off
unless enabled, images converted and cached per tenant.

**Alternatives.** The ADR verified Cloudflare's surface and rejected a
container runtime on the host (no isolation gain over the process tier).
The maintainer's decision was "Build it all".

**What happened.** It was built in full and has the largest bug tail of
any single feature: amd64-only sandbox images needing arm64 rebuilds
(#494), an uncapped image cache (#476), exec losing stdout under concurrent
execs (#611), four timing bugs in the polyfill (#755, #762, #770, #772), a
fence inheritance bound (#842). The isolation claims the Cloudflare review
checked held (#340: fresh scratch disks, cold-boot containers, per-tenant
image cache; ledger C-imagecache).

**Verdict: sound, costly.** The decision matches the use case (agents run
arbitrary code) and put that code on the strongest tier. The cost is
surface area: containers are a second product inside the first, with their
own image pipeline.

### 3.17 ADR-003 (and 004): workerd as the engine; a Go tsnet core

**Decision.** 003: workerd, for Workers and DO API compatibility, Apache-2.0.
004: the host's tailnet layer is Go tsnet behind an internal interface so a
future tailscale-rs core could replace it.

**Alternatives.** 003 records none (one line). The RFC §11 rejected a custom
DO engine and an SDK in every runtime. 004 weighed tailscale-rs and found
it lacking app caps, MagicDNS, Serve and Services.

**What happened.** workerd was the right and only choice, and its costs are
the platform's biggest external dependency risk: every `serve` runs
`--experimental` (`hostd/seatbelt.go:154`, `hostd/workload.go:726`);
facets, cluster mode, Python snapshots and Workflows all sit behind that
flag; the hardening that makes isolates safe for untrusted code at
Cloudflare is not in the open-source build (#333) and the shipped binaries
have no V8 sandbox (`docs/security-model.md`, #338); the project has a standing
rule not to open upstream PRs or issues, so every gap is carried locally
(ADR-056 option C, "upstream public hook", is the stable path and is
foreclosed in practice). 004 never happened: the interface does not exist,
non-test code imports 19 `tailscale.com` packages (including `ipn`,
`wgengine/filter`, `derp`, `net/netns`) and 10 gVisor packages, and the
`go.mod` comment explains the pin to a main commit because netd "reaches
into tsnet, ipn and gVisor internals". That pin has bitten twice (#746,
#738).

**Verdict: 003 sound, costly; 004 premature.** 003's Consequences section
should exist and should say: experimental flag always on; no Cloudflare
hardening; weekly churn in the parts tailworks depends on; a bump gate
(ADR-041 §6) is the mitigation. 004 should be closed as "Withdrawn: the Go
core is the design; no seam is maintained."

### 3.18 ADR-009/019: the hybrid and the facets

**Decision.** 009: take design B's control and security model (controller
owns node lifecycle and key custody; platform-set egress; key release tied
to the lease) and design A's upstream alignment (stock DO namespaces, "no
facets", distribution via workerd cluster mode "through public hooks").
019 rule 5: per-object outbound attribution relies on Dynamic Worker facets
(experimental), which lose alarms; until upstream WD-3 lands, choose per
class.

**What happened.** The B half held and is why the red team's cross-tenant
attempts failed. Two of A's specifics were reversed in practice: facets are
the mechanism for every class with a node (ADR-006 amendment: "listing it
with tags opts it into a node per object and facet mode"), and cluster mode
was adopted as shipped (ADR-056 option A), not through public hooks. WD-3
never landed and cannot be asked for under the no-upstream-PRs rule, so the
"facet mode or alarms" choice (#492's semantics change) is permanent until
upstream changes on its own.

**Verdict: 009 sound; 019 sound.** The reversal is the right engineering
(facets are what gives per-object egress without a patch), but 009's
"Rejected: B's facets" line is now wrong and unamended, which is exactly the
kind of thing #101 was about.

## 4. Patterns

1. **Two corpora.** The design-phase ADRs (001–027, backfilled 2026-11-14)
   are terse and several are stale; the build-phase ADRs (028–060) are
   evidence-rich and honest about what is not built. A reviewer who stops
   at the first page gets the wrong impression of the second.
2. **The 2026-11-15 batch.** Eleven ADRs dated that day (036–041, 044–048),
   all "Accepted 2026-11-16, built and shipped in v0.2.0". Design and build
   in 48 hours produced the two `questionable` store decisions (038, 044),
   the retrofit ADR (041) and the day-after security fix (043). The
   batch also produced sound work (034, 045–048). The lesson is not "slow
   down" but "the review that caught #38 should run before the batch ships,
   not the day after".
3. **Compatibility-driven defaults versus the product's own model.** Where
   Cloudflare parity set a *feature's shape* (bindings, `ctx.container`,
   assets, Pages, Python) the decisions were sound. Where parity set a
   *security default* the review found the cost: internet egress on by
   default (049). Where the product's own model set the default it held:
   public ingress opt-in (029), per-object identity (006), containers
   without internet (032). The one inconsistency is 049 versus 032.
4. **Reversals within days.** 026→042 (7 days), 049→054 (2 days: the
   rejected alternative, delivered), 055→057/058/059 (16 days: three
   decisions and a consequence), 044→060 (25 days), 012's v1 gate →056
   (adopted without the gate). Each reversal is recorded, which is good;
   none of the originals was amended in its decision text, only in a status
   line, which is how a reader of 026 or 044 is still misled.
5. **Consequences under-stated at decision time, measured later.** 006 (no
   alternatives until #114 forced them), 003 (no Consequences at all), 023
   (the side-channel residual arrived via #333/#334 fifteen days later),
   044 (#38 the same day, by the implementer). The build-phase ADRs
   improved on this: 030 and 056 state their residuals up front.
6. **Promises the MVP shipped without.** 012's async backup, 010's
   assertions, 018's per-object DEKs, 020's setec custody and N≥2
   replicas, the RFC's key rotation and tier-3 kill. #101 fixed the RFC
   with an as-built table; the ADRs still carry the promises in their
   decision lines.
7. **Zombie `Proposed`.** 004 and 018 have been Proposed for five weeks and
   the index pretends they are live.
8. **Decisions with no ADR** (§2b): the default tier, the Node runtime on
   the host, netd as a library, the custody default, locks, cron, the
   `tailscale.com` pin, the unit of isolation. Together these are the
   security architecture of the process tier, and none of it has a
   decision record.
9. **Living ADRs.** 041 (14 commits), 036 (9), 038 (7) and 060 (1,862
   lines) are used as contracts and options documents. That is a healthy
   habit with a cost: the index row for 060 cannot tell a reader what was
   decided.
10. **What the process does well.** Statuses say "built", "not built" and
    where the results are; amendments are dated and attributed to the
    maintainer by name; residual risks are analysed and disclosed (030,
    H24) rather than waved away; "Lesson" lines exist (025); numbered
    claims (060) make critique citeable; the no-ADR-number-on-a-branch rule
    (AGENTS.md rule 5) has removed a class of merge conflict. None of this
    is amateur.

## 5. Answer

**Have any bad design choices been made?** No decision in the 57 is `wrong`
in the sense of needing to be unwound, and nothing in the record points to a
design-level security hole that shipped unknowingly: the red team's
findings were at the edges of sound decisions, and the three design gaps
the Cloudflare-threat-model review found (#333, #334, #338) were disclosed
within a day. Three decisions are `questionable` on the evidence of their
own consequences, five were `premature`, and the most consequential
security decision in the product (the process tier as the default for a
platform whose flagship workload is agents) has no ADR at all. That last
point is what a coworker reading `docs/design/adr/` would call amateur
hour, and it is a documentation failure, not a design one.

**Ranked: wrong or questionable (none wrong).**

1. **Process tier by default, undocumented** (§3.4; `questionable`). The
   default runs code the docs say not to trust, for a use case where the
   code cannot be trusted, with none of Cloudflare's isolate hardening,
   and no ADR weighs it. Right-but-under-documented if the answer is "that
   is the laptop default and multi-tenant hosts should use microVMs";
   `wrong` if the answer is "agents on the process tier is the product".
2. **Internet egress on by default plus raw TCP to any port** (ADR-049/052;
   `questionable`). Reversed a measured rule for compatibility, costs the
   operator's address, and the rate cap that would bound it is still
   "none" (#339 disclosed, not fixed).
3. **Platform stores journaled through mgmt** (ADR-044/038; `questionable`,
   right then, wrong now). The maintainer rejected the principle; ADR-060
   superseded it for bucket installs; the bucketless D1 mode still has
   inexact replay (Q.15 open).
4. **WIF as the default mint mode** (ADR-026 d.3; `premature`). Built and
   removed in seven days; a week of work and an unamended ADR-021.
5. **On-behalf-of assertions** (ADR-010; `premature`). Never built; the
   RFC's security table rested on it for three weeks.
6. **The MVP's async backup** (ADR-012; right then, under-delivered). The
   decision line still promises it; bucketless installs never got it.
7. **Every class a facet by default** (ADR-006/019 as first shipped;
   wrong until #492). A three-line file changed DO semantics; fixed on
   2026-11-25.
8. **Zombie proposals** (ADR-004, ADR-018; `premature`). Harmless, but the
   index lies about them.

**Decisions that were clearly right, with the evidence.**

- **Per-object tailnet identity** (005/006): the differentiator; measured
  (2.5–4 MB/node); the thing grants, flow logs and `tw kill` act on; the
  red team never crossed the netmap.
- **Leases as conditional writes, no Raft, database as clock, self-fence**
  (011/028): chaos suites found races, never a split-brain write.
- **Node certificates and `CapMap ∩ lim`** (025): turned a cosmetic control
  into an enforced one (RT-01) and the lesson was written down.
- **netd owns all egress** (019 rules 1–4): C17 holds; the only bypass is
  the Node runtime, which is disclosed.
- **Public ingress opt-in, through netd, no gateway** (029): every finding
  was at the edge and fixed; the opposite of Cloudflare's default, and
  better for this product.
- **OAuth-only minting** (042): the simplification that made the onboarding
  tractable.
- **Snapshot restore with private pages** (030): the residual was measured
  and disclosed, not assumed away.
- **Root helper with fds, not paths** (024): held through two hardening
  rounds.
- **Adopt workerd's cluster mode rather than fork** (056): the only path
  compatible with the no-upstream-PRs rule and weekly upstream churn.
- **Spec-first API** (027) and **one release train with tested upgrades**
  (041): the two decisions that let a dozen parallel branches land.
- **Team tenants with owner tags** (043): closed a real cross-tenant hole
  the day after it could have mattered.

**Right then, wrong now.** 044/038 (journal in mgmt) and 012's single-host
scope: both correct for v0.2.0, both superseded by 056/060 where a bucket
exists, both still the shipped behaviour without one.

**Right but under-documented.** The process-tier default (§3.4), netd as a
library, the custody default, the Node runtime, locks and cron (§2b);
009's reversed specifics; 021's stack; 007's "tenant code runs in VMs".

## 6. Issue drafts

Filed 2026-12-12 as #913–#915, #917–#920 (label `audit-2026-12`; tracking #855), in the order below.


### Record the default-tier decision and what an operator who distrusts the code should do
- Workstream: adrs
- Impact: high · Verdict: questionable
- ADRs: 007, 023 (and none: the default has no ADR)
- Evidence: RFC As built §1/§4.8 "Differs" (ADR-007 says microVMs; the default is the process tier); `docs/security-model.md:70` "Don't run code you don't trust on it"; #333, #334, #338 (no frozen clock, no host-mitigation check, no V8 sandbox in the shipped workerd); #530 removed `-default-tier` as "not an isolation floor"; the README's flagship use case is agents.
- Already known: partially: the residuals are disclosed in `docs/security-model.md` ("Side channels inside a workload", "Side channels") and THREAT-MODEL §3.1; the decision itself is recorded nowhere.
- What to change: draft `ADR-069` (drafted as ADR-069): the process tier is the default because it runs everywhere and is a sandbox against bugs, not a boundary against hostile code; a workload running code its owner does not trust declares `"tier": "microvm"` and a host without it refuses (`tier_unavailable`, as today); `tw deploy` warns when an agent template or a public route lands on the process tier of a multi-tenant host; the host's side-channel posture becomes a `tw doctor` check (#334 option 1) and a placement input. Amend ADR-007's status to say the microVM tier is opt-in.
- Done when: ADR merged with status updated in the index; ADR-007 amended; follow-up issues filed for the deploy warning and the doctor check.
- Suites to run: n/a (design)
- Labels: audit-2026-12, documentation, needs-decision
- Decision needed: (a) keep the process tier as the default everywhere and document the trust statement (recommended: it is the laptop and VPS reality, and the microVM tier is one line away); (b) microVM by default where KVM or Virtualization.framework is present, process tier only where neither is (cost: a measured cold-start regression, 0.6 s cold or 28–100 ms from the snapshot pool, and a Breaking note); (c) a per-workload `"trusted": false` that forces microVM and is set by the agent templates. Meanwhile the disclosure in `docs/security-model.md` stands.

### Egress abuse policy: raw TCP opt-in and a per-workload flow cap (supersedes parts of ADR-049/052)
- Workstream: adrs
- Impact: high · Verdict: questionable
- ADRs: 049, 052, 054, 019 (rule 1)
- Evidence: #339 (ledger `H-egress-abuse`, Low/Medium, disclosed; rate cap and TCP opt-in deferred); `docs/limits.md` "Limits that don't exist" (new internet flows per workload: none); THREAT-MODEL B11 (the destination cannot tell tenants apart); #333 (on-by-default egress supplies the remote timer); ADR-019 rule 1 was measured and reversed by ADR-049 without new measurements; ADR-032 D4 gives containers the opposite default.
- Already known: partially: #339 (closed by the port-25 policy with the cap "deferred"); the ledger row is open as disclosed.
- What to change: draft `ADR-egress-abuse-policy`: HTTP(S) `fetch()` stays on by default; raw TCP to the internet (`connect()`, `node:net`, CONNECT) is off by default and on per workload through port-qualified `tailnet.egress.internet` entries (ADR-052 §6 syntax); a per-workload token bucket on new internet flows with a typed refusal and one rolled-up audit record per refused flood (as C03 does for public ingress); `docs/security-model.md` states the Worker and container defaults side by side. Code: a netd token bucket; a schema default change for TCP with a Breaking note.
- Done when: ADR merged with status updated in the index; ADR-049 and ADR-052 amended to point at it; follow-up issues filed for the bucket and the default change; the ledger row moves from disclosed to fixed.
- Suites to run: `make e2e-compat` (confirm no upstream example needs raw TCP to the internet by default); `make e2e-observability` (audit records)
- Labels: audit-2026-12, documentation, needs-decision
- Decision needed: (1) rate cap only, keep TCP on (smallest change; still any port from the host's address); (2) TCP opt-in only, no cap (closes the mail/scan case; floods of `fetch()` remain); (3) both (recommended: it is #339 options 2 and 3, and the container default already shows users accept opt-in for the dangerous half); (4) accept and leave as disclosed. Meanwhile the port-25 refusal and the disclosure stand.

### Close the journaled-D1 correctness question (ADR-060 Q.15) and restate ADR-044/038 as the bucketless mode
- Workstream: adrs
- Impact: medium · Verdict: questionable
- ADRs: 044, 038, 060
- Evidence: #38 (maintainer: the control plane should not be on the tenant write path); ADR-060 T.9/T.9a (statement replay re-evaluates `random()`, `datetime('now')`, `CURRENT_TIMESTAMP`; D1 replicas hold different values) and Q.15 (refuse, warn or document: undecided); `status/design-38-stores-off-mgmt.md` (mgmt opens tenant plaintext in `tw kv key get/list` and `tw r2 object list`; `fenceStore` outside the append transaction); #120 (no per-tenant store cap).
- Already known: partially: ADR-060 lists Q.15 as open; #38 is open as the architecture review.
- What to change: amend ADR-044 and ADR-038 so the decision line itself says "the journal is the bucketless mode; with a DO bucket see ADR-060"; decide Q.15 and record it in ADR-038 (recommended: `tw deploy` warns when a D1 migration uses a non-deterministic default and the install has no bucket; `docs/d1.md` states that a rebuild re-evaluates them); close #38 with a pointer to ADR-060 or rescope it to the bucketless mode.
- Done when: ADRs amended with status updated in the index; Q.15 recorded as decided; #38 closed or rescoped; a follow-up issue for the deploy warning.
- Suites to run: n/a (design); the follow-up runs `make test-pg` and `make e2e-placement` (D1 across moves)
- Labels: audit-2026-12, documentation, needs-decision
- Decision needed: Q.15 as above: (a) refuse non-deterministic defaults in journaled D1 (breaks compat); (b) warn at deploy and document (recommended); (c) document only. Meanwhile the behaviour is as ADR-060 T.9a describes.

### Policy for the `tailscale.com` dependency: tag or main commit, and the stock-client gate
- Workstream: adrs
- Impact: medium · Verdict: process
- ADRs: 004, 015 (and none: the pin is a `go.mod` comment)
- Evidence: `go.mod` comment (pinned to main commit 5030108 because netd "reaches into tsnet, ipn and gVisor internals"; un-pin "once e2e-placement and e2e-real pass"); #746 (pin could not talk to stable client 1.106.4) and #738 (v1.107.0-pre broke the WireGuard handshake with stock clients on Headscale; open, `needs-decision`); non-test code imports 19 `tailscale.com` packages and 10 gVisor packages; ADR-004 (the "swappable core") is still Proposed.
- Already known: partially: #738 proposes a stock-client step in `e2e-headscale` and draft Dependabot PRs; the dependency policy itself is unrecorded.
- What to change: draft `ADR-tailscale-dependency`: which `tailscale.com` ref tailworks follows (a tagged release, or main with a stated reason and a stated exit), which internal packages it may import and why, and the gate every bump passes (a stock client at the current stable release against a tailworks node on Headscale and on testcontrol, plus `e2e-placement`). Close ADR-004 as Withdrawn in the same change.
- Done when: ADR merged with status updated in the index; ADR-004 marked Withdrawn; #738's gate items filed or linked as the follow-ups.
- Suites to run: `make e2e-headscale`, `make e2e-placement`; `make demo-test` (the only suite with a stock client today)
- Labels: audit-2026-12, documentation, needs-decision
- Decision needed: (a) follow tagged releases, accepting the five-week rollback the comment describes (recommended once the stock-client gate exists: tags are what Headscale and stock clients are tested against); (b) stay on main with a mandatory stock-client gate per bump; (c) stay as is. Meanwhile #738's recommendation 1 (verify v0.6.0 on a real tailnet from a stock client) decides whether a patch release is needed.

### Backfill short ADRs for the shipped decisions that have none
- Workstream: adrs
- Impact: medium · Verdict: process
- ADRs: 007, 018, 022, 023 (adjacent)
- Evidence: §2b of this report: the Node runtime on the host (`docs/node-tier.md`; RT-08 High; ADR-022 sketched it inside the microVM), netd as a library in tw-hostd (RFC As built §4.1 "Differs"), the AES-GCM file custody default (ADR-018 still Proposed), locks (`docs/locks.md`), cron triggers (`docs/cron-triggers.md`; #566), the workload as the unit of isolation (RFC As built §4.8 "Not built").
- Already known: no (each behaviour is documented; no decision record exists).
- What to change: one short ADR each (Context, Decision, Alternatives, Consequences, Status), written from the existing docs and findings, numbered at merge per AGENTS.md rule 5: `ADR-node-runtime`, `ADR-netd-in-hostd`, `ADR-custody-default` (also marks ADR-018 Superseded), `ADR-locks`, `ADR-cron-triggers`, `ADR-isolation-unit`. No code change.
- Done when: six ADRs merged with index rows; ADR-018 marked Superseded; `TestADRIndex` passes.
- Suites to run: n/a (design); `make lint-docs test-docs`
- Labels: audit-2026-12, documentation, agent-ready

### Amend the early ADRs whose decision text no longer describes the system
- Workstream: adrs
- Impact: low · Verdict: process
- ADRs: 004, 007, 009, 010, 012, 013, 020, 021, 026
- Evidence: 004 and 018 Proposed for five weeks; 007 says tenant code runs in microVMs; 009 says "Rejected: B's facets" and "cluster mode through public hooks" while facets are the default mechanism and ADR-056 adopted cluster mode as shipped; 010 never built (RFC As built §4.6; #471); 012's decision line promises an async backup that was never built; 020 and 021 name setec, a Funnel issuer and "stores no auth key", all gone since ADR-042; 013 and 026 carry a superseded WIF default in their decision text.
- Already known: partially: #101 fixed the RFC and added status lines; the decision lines were left as written.
- What to change: in each ADR, add one dated amendment paragraph under the decision stating what changed and which ADR did it, and update the index row's status (`Withdrawn` for 004; `Deferred, not built` for 010; `Superseded in part by ADR-042` for 013/021/026; `Amended` for 007/009/012/020). Keep the original text; do not rewrite history.
- Done when: nine ADRs amended; index statuses updated; `TestADRIndex` passes.
- Suites to run: n/a (design); `make lint-docs test-docs`
- Labels: audit-2026-12, documentation, agent-ready

### ADR template and index check: required sections, and a status that says what was built
- Workstream: adrs
- Impact: low · Verdict: process
- ADRs: all
- Evidence: 002, 003, 011, 013, 014, 015, 020 have no Alternatives or Consequences; 003 has one line; ADR-060 is 1,862 lines with the decision in §8–§9 and an index row that cannot say what was decided; the draft `tailnet-https.md` has been unnumbered since 2026-11-24; eleven ADRs were accepted and built within 48 hours on 2026-11-15/16 and two of them are the `questionable` verdicts above.
- Already known: no.
- What to change: `docs/design/adr/TEMPLATE.md` with required headings (Context, Decision, Alternatives considered, Consequences and residual risks, Status with "built / not built / where the results are"); extend `TestADRIndex` to require those headings in any ADR dated after the template lands, and to fail when a slug draft is older than 14 days without an open PR naming it; a convention that an ADR over about 400 lines moves its options analysis to `docs/design/notes/<slug>.md` and keeps the decision in the ADR (apply it to 060 as the first case).
- Done when: template and test merged; 060 split with its index row stating the decision (two modes); `tailnet-https.md` numbered or closed.
- Suites to run: n/a (design); `make lint-docs test-docs`
- Labels: audit-2026-12, documentation, agent-ready

## Not verified

- Behaviour on a real tailnet (registration pacing, Funnel limits, the
  Headscale handshake break in #738) was taken from the ADRs' and issues'
  own measurements; nothing was run against control for this review.
- ADR-060's built steps were checked against `status/stores-replicated-v10.md`
  and the ADR's "Built" line, not by running `make e2e-do-cluster`.
- The V8-sandbox status of the shipped workerd builds was taken from
  `docs/security-model.md` (not compiled in, checked 2026-11-24 under #338),
  not re-measured here.
- The hosted case (RFC §4.4) was not evaluated; ADR-002 defers it and
  every verdict here assumes self-hosted.
