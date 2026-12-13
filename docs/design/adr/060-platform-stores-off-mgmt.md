# ADR-060: Platform stores leave mgmt's write path where DO storage is replicated: replicated DO storage with a bucket, the mgmt journal without

**Date:** 2026-11-21 (drafted as ADR-060), revised
2026-12-10.
**Status:** Accepted 2026-12-10 (Ross): **Option I** (REC.9–REC.17, with
the decisions under §9). Built 2026-12-11 (next paragraph), except step
3a, which was dropped (Q.19); the order of work was REC.11 and REC.11a,
starting with V.10. Results: `status/stores-replicated-v10.md`,
`make e2e-do-cluster` (`e2e/docluster:TestStoresReplicated`). Amends
[ADR-044](044-platform-stores.md) §3, §4, §6 and §8 and the durability
parts of [ADR-038](038-d1-databases.md) for stores in replicated workloads.
Options A–H, the comparison and the as-built analysis they were weighed
against are kept as the record of what was weighed, in
[notes/platform-stores-off-mgmt.md](../notes/platform-stores-off-mgmt.md)
(moved there 2026-12-12, issue #920, so this file holds the decision).
**Built (2026-12-11):** steps 1–6 of REC.11/REC.11a except 3a: V.10 (#801),
retire (#811), the replicated store path (#813), KV admin through the
holder (#815), the R2 index (#818), recover and 7-day retention (#819),
rejournal (#820), and the durability docs (#821). Step 3a (automatic
failover of KV/D1-only workloads) is dropped (Q.19 below, revised).

**Revised 2026-12-10 (Option I).** Since this draft, ADR-056 was accepted
and built: workerd's cluster mode replicates a workload's whole DO
storage, `Store` objects included, to a bucket the operator brings, with
the ack held until the bucket has the write (#690, #698, #718), and
replicated workloads fail over by themselves (#786). Ross's direction on
#542 (2026-12-10): **make it two modes. With a DO bucket, D1 and KV live
in replicated DO storage and mgmt's journal drops off their path; without
one, the mgmt journal stays as it is.** Option I below is that design.
REC.9–REC.15 replace REC.1–REC.4a; B stays on record as the path for a
bucketless multi-host install, which nobody needs yet. New facts are
T.21–T.28, new questions Q.16–Q.21, new checks V.9–V.14.

**Ross's position (issue #38):** "I do not think the control plane should be
on the write path for tenant data at all. I'm interested in seeing other
options more fully sketched out."

**How to read and amend this doc.** Every claim is numbered: `T.n` for
today's design, `G.n` for goals, `X.n` for shared building blocks, the
option's letter for each option (`A.1`, `A.2`, … for Option A; Option G
uses `HY.n` so it doesn't collide with the goals), `R.n` for what stays on
mgmt, `P.n` for prerequisites, `REC.n` for the recommendation, `Q.n` for
open questions and `V.n` for things to measure before accepting.
A reviewer can cite `B.14` and an amendment can replace one claim without
renumbering the rest: add `B.14a` rather than shifting numbers. Each option
has the same subsections in the same order, so options can be compared
section by section.

Claims with a letter suffix (`B.12a`) and claims numbered past an
option's original last claim were added by the critique rounds recorded
as comments on PR #226 ("Critique round N").

**Where the numbered claims live (2026-12-12).** This file keeps the
decision: the goals (`G.n`), Option I (`I.n`), what stays on mgmt (`R.n`),
the prerequisites (`P.n`), the recommendation (`REC.n`), the open questions
with Ross's decisions (`Q.n`) and the checks (`V.n`). The as-built analysis
(`T.n`, §1), the shared building blocks (`X.n`, §3), the options A–H (§4)
and the comparison (§7) are in
[notes/platform-stores-off-mgmt.md](../notes/platform-stores-off-mgmt.md);
a reference to one of them below points there. Section numbers are the
original ones in both files, so `§4` or `B.14` still resolve.

---

## Context

- **What ADR-044 built (2026-11-15).** Every storage binding (KV, D1, the
  R2 index; Queues as a broker) is a platform-owned SQLite Durable Object in
  the workload's workerd whose writes are appended first to a sealed,
  lease-fenced journal in mgmt, and a host rebuilds a store by replaying the
  journal. It shipped RPO 0 across moves before any Durable Object storage
  had it. Claims `T.1`–`T.28` in the
  [notes](../notes/platform-stores-off-mgmt.md) (§1) describe that design
  as built, with its costs: every write waits on mgmt (T.10), mgmt's
  database holds sealed tenant data up to 1 GiB per D1 database with no
  compaction, statement replay is inexact for non-deterministic SQL (T.9,
  T.9a), and mgmt's own admin paths open tenant plaintext (REC.3b).
- **The maintainer's principle** ([#38](https://github.com/rosskukulinski/tailworks/issues/38)): the control plane should
  not be on the write path for tenant data at all.
- **What changed.** ADR-056 (2026-11-30) replicates a workload's whole DO
  storage, `Store` objects included, to a bucket the operator brings, with
  the ack held until the bucket has the write, and replicated workloads
  fail over by themselves. A replicated workload's KV and D1 writes were
  therefore made durable twice (T.21). Ross's direction on #542
  (2026-12-10): two modes.
- The bucketless D1 mode's replay question (Q.15: refuse, warn or document
  non-deterministic defaults) was decided 2026-12-13
  ([#915](https://github.com/rosskukulinski/tailworks/issues/915)): warn at
  deploy and document, recorded in ADR-038 as amended and under §9 below.

### 2. Goals, non-goals and constraints

- **G.1** No per-write call to mgmt for KV, D1 or R2-index writes, and no
  per-read call either (T.10).
- **G.2** No tenant data in mgmt's database, and ideally none passing
  through the mgmt process (T.6). mgmt keeps metadata: which stores exist,
  their incarnations, keys in custody, leases and epochs, degraded records,
  audit.
- **G.3** Keep what ADR-044 got right: an acknowledged write survives a
  host loss (RPO 0) where we promise it; two hosts never diverge a store;
  data is sealed at rest outside the host; delete crypto-shreds.
- **G.3a Clarification (round 3).** "Two hosts never diverge a store"
  holds for the journal (the order and content of entries). It doesn't
  hold for D1's materialized copies on replicas (T.9a), today or under
  A–D. Only exact replay (F, or E for one host) or a single copy per
  store gives it.
- **G.4** No reads of workerd's private files unless the option says so
  and pays for it (ADR-012, RFC §14 P3 "No reads of private workerd
  files").
- **G.5** Works on both tiers (process, microVM) and on a single-host `tw
  up` homelab without new infrastructure there.
- **G.6 Non-goal:** global read replicas, point-in-time restore of
  arbitrary times, sharing stores between workloads. None of the options
  block them.
- **G.7 Non-goal:** Queues (T.13). §5 says why they are a separate design.
- **G.8 Constraint:** mgmt stays the authority for leases and epochs
  (ADR-011, ADR-028). Every option below is judged on whether it needs mgmt
  *per write*, *per lease change*, or *not at all*. "Off the write path"
  in this doc means per lease change at most.

## Decision

Option I, as recommended in §8 (REC.9–REC.17) and decided in §9: **two
modes.** With a DO bucket, a workload's KV namespaces and D1 databases
(and, since step 5a, its R2 index) live in its replicated DO storage and
mgmt's journal is retired from their path; without a bucket, the ADR-044
journal stays as it is. The operator's only choice is the bucket. The
option's claims follow, as they were weighed against A–H in the
[notes](../notes/platform-stores-off-mgmt.md) (§4, §7); every option has
the same subsections (summary, write path, durability and mgmt-down
availability, fencing, custody, move/takeover/host loss, compaction and
growth, replay exactness, operator burden, workerd file layout, migration,
failure modes, verdict).

### Option I: two modes. Replicated DO storage where there is a bucket, the mgmt journal where there isn't (claims I.n; added 2026-12-10)

**Summary.**

- **I.1** Each store runs in one of two modes, fixed when its `Store`
  object starts:
  - **journaled**: today's ADR-044 path, unchanged (journal in mgmt,
    replay on a new host);
  - **replicated**: the `Store` object's own DO storage is the only
    durable copy. ADR-056's cluster mode ships it to the bucket before
    the ack. There is no append to mgmt and no catch-up from mgmt.
- **I.2 A store is replicated only when all hold:**
  - its instance runs in cluster mode (T.21, T.23): hostd decides this
    per instance and tells the `Store` objects through the platform
    worker's config;
  - its kind is KV or D1. The R2 index stays journaled (I.17);
  - it isn't a replica group's store (T.25, I.16);
  - mgmt has recorded the store as **handed over** (I.11). Until then it
    stays journaled, even in cluster mode.
- **I.3** The operator's choice is the bucket. An install with
  `-do-bucket` gets replicated stores for every workload that can have
  them; one without keeps today's behaviour. There is no per-store or
  per-binding switch (Option G's classes stay unbuilt, REC.5).

**Write path and latency.**

- **I.4** A write is one `transactionSync` on the `Store` object. The
  output gate holds the answer until the bucket has the commit (T.22).
  D1 executes once: the dry run (T.3) existed only because a committed
  local apply couldn't be undone if the append failed, and a failed
  bucket commit is discarded by workerd instead.
- **I.5** Latency becomes ADR-056's gated commit (one upload plus one
  read of the ownership record; about 10 ms to a bucket on the same
  network, docs/do-replication.md) in place of a tailnet round trip to
  mgmt plus mgmt's SQL transaction. V.9 measures both.
- **I.6 Reads never call mgmt.** There is no freshness catch-up (T.7,
  T.10): the object is the only copy, so a read is local. P.1's circuit
  breaker still matters for journaled stores.

**Durability, RPO and mgmt-down availability.**

- **I.7** RPO 0 on host loss for acknowledged writes, as today (G.3), from
  the bucket instead of mgmt.
- **I.8** mgmt down: replicated stores keep reading and writing (today
  writes are refused, ADR-044 §8). The ADR-028 fence still stops
  workloads with tenant DO classes after 30 s (T.11); KV/D1-only
  workloads keep serving.
- **I.9** Bucket down: the workload's workerd stops about 11 s into a
  full stall and restarts when the bucket answers (ADR-056 Gap 1, #696).
  That already holds for every replicated workload today, stores
  included, so I adds no new outage. It trades the mgmt dependency for
  the bucket one.

**Fencing.**

- **I.10** The bucket's ownership epoch decides which process may
  acknowledge a write to each `Store` object, as for tenant DOs (ADR-056
  Q6). mgmt's per-call `fenceStore` (T.5) no longer runs for replicated
  stores. Placement keeps the workload on hosts with the same bucket
  (T.24), and the lease still decides which host runs it (G.8).

**Hand-over, and the stale journal.**

- **I.11 Hand-over is recorded in mgmt, once per store.** The first time
  a journaled store's object starts in cluster mode, it catches up from
  the journal as today, then asks mgmt to **retire** the journal:
  `POST …/stores/{kind}/{name}/retire` with its `after` (= head) and
  incarnation, fenced to the lease holder and conditional on the head,
  like an append. mgmt sets the store's mode to `replicated`, keeps the
  head as `retiredAt`, and refuses later appends and reads with
  `store_replicated`. Only after mgmt answers does the object stop
  appending. A crash between the two leaves a store that is retired in
  mgmt and still journaled locally; its next append gets
  `store_replicated` and it switches then.
- **I.12 The stale-journal hazard.** After hand-over mgmt's journal is
  frozen at `retiredAt` while the live data moves on. If the workload
  ever ran journaled again (`--force-takeover` to a host without the
  bucket, or the bucket turned off), replaying the frozen journal would
  silently serve old data. So a journaled object never restores from a
  retired journal: `read` on a retired store answers `store_replicated`,
  and the object starts **degraded** (`store_degraded`, reads and writes
  refused) with a message naming the cause and the fix. This mirrors
  ADR-044's "degraded rather than wrong".
- **I.13 Going back (bucket off) is explicit.** `tw d1|kv repair
  --from-host` (name to be decided) re-seeds a retired store's journal
  from a live replicated copy: the operator runs it while the workload
  still runs replicated, the object snapshots its tables as journal
  entries (D1: P.2's streaming export; KV: one entry per live key), mgmt
  replaces the journal under a new incarnation and clears `retiredAt`.
  Without that, turning the bucket off leaves replicated stores degraded
  on purpose.
- **I.13a Recovery from a retired journal** (added with REC.16a).
  `tw d1|kv recover --from-journal <store>` rebuilds a store from its
  retired journal under a new incarnation, through the lease holder (as
  `tw d1 …` admin does, T.27), and names the date of the data it
  restores (the hand-over time) in its confirmation prompt and in the
  audit record. It is for a store whose bucket copy is lost or wrong, and
  works only while the retired journal is kept (REC.16a); afterwards it
  says so and points at mgmt backups. docs/do-replication.md already tells operators that turning
  the bucket off keeps each host's local copy only.
- **I.14 Forced moves off the bucket.** `forceTakeover` to a host without
  the bucket (T.24) starts tenant DOs empty, as documented, and starts
  retired stores degraded (I.12), not empty and not stale. The
  `move_unconfirmed` / `takeover_unconfirmed` messages and the drain
  refusal must say so when the workload has replicated stores (to build
  in REC.11 step 2).

**Custody and encryption.**

- **I.15** mgmt no longer sees replicated stores' plaintext (G.2): there
  are no appends or folds. The bucket holds pages unencrypted by
  tailworks, as for tenant DOs (ADR-056 Gap 4); encryption at rest is the
  bucket's server-side encryption. That is weaker than today's
  AES-GCM-sealed journal for the same data, and Q.17 asks whether to
  accept it. Delete: today it crypto-shreds the store's key. A replicated
  store can only be deleted by dropping its data in the object (the
  kind's `reset`), and the old pages stay in the bucket until workerd's
  log compaction drops them (not yet measured). A bucket backup keeps
  them until its own retention expires (Q.18).

**Move, takeover, host loss.**

- **I.16 Replicas keep the journal.** A replica group's stores stay
  journaled (T.25). Each replica in cluster mode is its own workload, and
  giving them one copy through the bucket would need cross-host routing
  to one owner, which hostd's loopback cluster addresses don't allow.
  Replicated D1 replicas would also make T.9a's divergence permanent.
- Otherwise moves are ADR-056's: the object restores from the bucket on
  the next host. Planned moves hand off at once (SIGTERM); a crash waits
  out workerd's 20 s node lease (#697). Automatic failover (#786) covers
  workloads with tenant DO classes; KV/D1-only workloads aren't moved
  automatically yet (Q.19).

**Compaction and growth.**

- **I.17 Growth is bounded by workerd's snapshots**, not by `ckey` (T.8):
  D1's 1 GiB of journal history (`StoreMaxBytes`) no longer applies to
  replicated stores. The R2 index stays journaled because the blob sweep
  reads it (T.26). Moving it needs the sweep to ask the holder's `Store`
  object, a follow-up (Q.20).

**Replay exactness.**

- **I.18 Exact.** Pages, not statements, so T.9's drift and the
  `tw d1 repair --skip` path don't arise for replicated stores (T.28 must
  confirm it for D1, V.10).

**Operator burden and new components.**

- **I.19** None beyond ADR-056's bucket. No new service, no new store
  format, no new credentials. The two modes do mean two durability
  stories to document per install shape (#542 phase 5).

**workerd file layout.**

- **I.20** No private files: workerd's own cluster mode does the
  shipping (G.4). It is `--experimental` and fast-moving (ADR-056 Gap 2),
  which is a dependency risk, not a layout read.

**Migration.**

- **I.21** Existing stores migrate by hand-over (I.11), lazily, the first
  time their object starts in cluster mode. A workload whose DO directory
  predates the bucket stays `local` (T.23), so its stores stay journaled;
  docs/do-replication.md's "Existing objects aren't imported" applies.
  Existing journals are retired, not deleted, so a mgmt restore from
  before the hand-over can still replay (Q.21).
- **I.22 Admin paths.** `tw d1 …` already reaches the holder (T.27).
  `tw kv key get/list/put` must move to the holder's `Store` object for
  replicated stores, as ADR-044's D1 admin already does (B.26's change,
  only for KV). While the workload isn't running there is no admin
  access to a replicated store (Q.4's trade-off, accepted for D1 today).
- **I.23 `tw backup`** copies the host's DO directory, which for a
  replicated workload can be behind the bucket (docs/do-replication.md).
  For replicated stores the bucket is the backup; `tw d1 export` gives a
  logical copy.

**Failure modes.**

- **I.24** A bucket that loses committed objects loses store data with no
  second copy. Today mgmt's journal would still hold it. The bucket check
  (#718) covers conditional writes, not durability; that is the
  operator's choice of bucket.
- **I.25** A cluster-mode bug in workerd now affects KV and D1, not only
  tenant DOs. Mitigation: the `e2e-do-cluster` suite on every workerd
  bump (#542 phase 1), with V.10's store cases added.
- **I.26** A retired store on a host that can't reach the bucket is
  degraded, not stale (I.12). That is an availability cost the operator
  sees and can fix (I.13).

**Verdict.**

- **I.27** Meets G.1 and G.2 for every store that can have them, keeps
  G.3 (RPO 0, no divergence, deletes) except encryption at rest by
  tailworks (I.15, Q.17), touches no private files (G.4) and changes
  nothing for a bucketless `tw up` (G.5). It is much smaller than B
  because workerd already does B's hard parts: the conditional log,
  fencing, snapshots and restore. Choose it.

## 5. What this doc does not move off mgmt

- **R.1 Queues (T.13).** Every queue operation is a write (send, claim,
  ack, retry), producers and consumers are different workloads on
  different hosts, and claims need visibility timeouts. An object-store log
  fits sends but not claims and acks at message rate. A direction that
  would fit Ross's principle: the queue lives in the *consumer* workload's
  Store object (its host is the broker, durable through B), and producers
  deliver to it over the tailnet through their hostd. That is ADR-039's
  rejected option 3 plus B, and it needs its own design (Q.2).
- **R.2 Admin writes and reads** move to the lease holder under B (B.26).
  mgmt stays on the *operator* path (authentication, audit, forwarding),
  which is control-plane traffic, but no longer stores or decrypts the
  data.
- **R.3 Store metadata** (existence, incarnation, degraded record, size
  for quotas) stays in mgmt. hostd reports sizes after snapshots, so `tw
  d1 list` still shows them.

## 6. Prerequisites, whichever option wins

- **P.1 Read-path circuit breaker** (issue #38 comment, T.10). After one
  failed or slow sync, serve the local copy and retry in the background;
  coalesce concurrent syncs; give syncs a deadline far below 30 s. Needed
  today against mgmt, and under B or C against their backend. Small,
  independent, can land first.
- **P.2 Streaming, chunked export and import** (T.14). Needed for
  snapshots (X.14) and useful on its own for recovery at the 1 GiB wall.
- **P.3 Correct the docs** that say reads keep working through an mgmt
  outage without qualification (RFC §9 SLO table "running objects
  unaffected", the KV and D1 pages), per T.10 and T.11.

## 8. Recommendation

- **REC.1 Adopt Option B for KV, D1 and R2 indexes.** It removes mgmt
  from every per-write and per-read path (G.1), takes tenant plaintext out
  of mgmt (G.2), keeps RPO 0 and linearizability (G.3), bounds growth and
  replay drift with snapshots, and touches no private files (G.4). It
  reuses the object store multi-host R2 installs already run, and `fs` on
  a homelab (G.5). mgmt is left with what a control plane should hold:
  which stores exist, keys in custody, leases, epochs and audit.
- **REC.2 Be clear about what B does not buy.** It swaps mgmt for the
  object store as the write dependency (B.10); write latency becomes the
  object store's and may be worse than today on a remote cloud store
  (B.5); workloads with tenant DO classes still stop after 30 s of mgmt
  outage (B.9); and the correctness of fencing now rests on the backend's
  conditional PUT (B.27).
- **REC.3 Order of work**, each step shippable on its own:
  1. P.1 (circuit breaker) and P.2 (streaming export/import): useful now;
  2. host-side sealing with key release (X.3) behind today's mgmt journal:
     mgmt stops seeing plaintext before anything else moves;
  3. the journal backend in hostd (conditional create, list, probe),
     barrier entries, `log/` objects; new stores only, behind a flag;
  4. snapshots and GC with tombstones (B.12, B.18), `skip` markers (B.20);
  5. migration of existing stores (B.25) and admin paths (B.26);
  6. retire host appends to mgmt's journal.
- **REC.4 If requiring an object store for multi-host is unacceptable**,
  choose C, shipped as a role of the mgmt binary with host-side sealing,
  epoch tokens and snapshot compaction. It meets G.2 and G.3 but keeps a
  stateful service and a second database on the path.
- **REC.1a Amended (critique round 1): B, with its corrections as part
  of the design, not follow-ups.** Sealed barriers and markers (X.9a), the
  clock-free stale-append check (B.12b), the head high-water mark and
  hash chain (B.13b), restore reconciliation (B.23a) and a racing probe
  (X.10b). The supported backends are those that pass V.2, named in the
  docs (expected: AWS S3, Cloudflare R2, MinIO, `fs` single-host), and
  "any S3-compatible store" is not the claim: Garage is expected to fail.
- **REC.1b Wording (round 3).** REC.1's "linearizability" means
  linearizable *writes* (the log order). Reads are served from the
  holder's copy, are stale by up to the kind's freshness while it is
  connected, and are unbounded under a partition (X.11a). D1 replicas
  don't hold identical copies (T.9a). B neither improves nor worsens
  either point.
- **REC.3a Order of work, amended.** Step 3 includes B.12b, X.9a and the
  hash chain from the first object written; B.13b's mark and B.23a's
  reconciliation land before step 5 (migration), because migration is when
  a lost tail would first matter for existing data. Migration is
  snapshot-based (B.25a) and refuses reads as well as appends (B.25b).
  The prefix-delete task (B.15a) ships with step 3, since new stores
  already leave objects behind when deleted.
- **REC.3b Correction (round 4): step 2 needs step 5's admin paths.**
  Once hosts seal (step 2), mgmt can no longer open entries, so every
  admin path that folds the journal *inside mgmt* stops working: `tw kv
  key get/list` (`mgmt/kv.go` `kvFold`) and `tw r2 object list` (ADR-036
  §8, which reads the bucket's journal in mgmt). The only alternative is
  mgmt releasing the key to itself, which defeats step 2. So moving those
  admin paths to the lease holder (B.26, and the Q.4 decision) belongs in
  step 2, not step 5. The `ckey` HMAC (`storeCKey`) has to move to the
  host with sealing too: today's mgmt-side compaction keeps working
  because it compares opaque HMACs.
- **REC.4a The fallback, amended.** If an object store is unacceptable
  (Q.1) or the operator's fails V.2, prefer B with a Postgres log (B.33)
  over C: same protocol, no new service, no mgmt role. C is better only
  if per-host access control to the journal (C.17's WhoIs check) matters
  more than running one service fewer (Q.12).
- **REC.5 Don't build A or G now.** Revisit a `snapshot` class only with a
  measured write-bound app (HY.4). (Round 4: if a class is ever built,
  build `async` (HY.5) rather than `snapshot`.)
- **REC.6 Pursue E separately**, for tenant DOs and Workflows, starting
  with an upstream ask for a public DO-storage backup/commit hook, and ask
  for F's change hook in the same conversation. Neither blocks REC.1.
- **REC.7 Reject D** for now (D.15).
- **REC.8 Queues stay in mgmt** until R.1 has its own design.

- **REC.9 (2026-12-10) Adopt Option I. It replaces REC.1–REC.4a.**
  Replicated stores for KV and D1 wherever ADR-056 replicates the
  workload; the mgmt journal unchanged everywhere else. B stays on record
  as the design for a bucketless multi-host install with mgmt off the
  path, which no install asks for yet.
- **REC.10 Keep the journal for** the R2 index (until the sweep moves,
  Q.20), replica groups (I.16), microVM-tier and pre-cluster workloads
  (T.23), and every install without a bucket.
- **REC.11 Order of work**, each step shippable on its own:
  1. V.10: D1 and KV through their bindings in cluster mode, restored
     exactly on another host. If it fails, stop here.
  2. mgmt: store mode, `retire` (fenced, conditional on head),
     `store_replicated`, and the degraded start on a retired journal
     (I.11, I.12). Expand-only migration.
  3. hostd passes the mode to the platform worker; `store.js` gets a
     replicated path (no append, no catch-up; one transaction); D1 drops
     its dry run there.
  4. `tw kv` admin paths through the holder (I.22).
  5. The re-seed path (I.13), recovery from a retired journal (I.13a),
     retention (REC.16a), the downgrade guard (REC.17), and the error
     codes and fixes in `docs/errors.md`.
  6. Docs: the durability table per install shape (#542 phase 5),
     ADR-044 and ADR-038 amendments, `make e2e-upgrade`.
- **REC.12** P.1 (the read-path circuit breaker) is still worth doing for
  journaled stores; P.2 (streaming export/import) is needed by I.13.
- **REC.13** REC.6 is now ADR-056 (built). REC.5, REC.7 and REC.8 stand.
- **REC.14** Don't turn hand-over on by default for existing installs
  with a bucket until V.10–V.13 pass; ship it behind a tw-hostd flag for
  one release (Q.16).
- **REC.15** The ADR-028 fence question (Q.7) is unchanged: replicated
  stores don't need it, tenant DO classes still do.
- **REC.14a Decided (Ross, 2026-12-10, Q.16): hand-over is on by
  default** once a bucket is set, with no flag. V.10–V.14 gate the
  release that ships it, not a flag.
- **REC.11a Order of work, amended by Q.19 and Q.20.** After step 3, add:
  3a. automatic failover (#786) for workloads whose only DO state is
  replicated stores (KV/D1-only workloads, which `BundleStateful` calls
  stateless); and after step 5, add: 5a. the R2 blob sweep asks the
  holder's `Store` object instead of mgmt (T.26), then the R2 index hands
  over like KV and D1 (REC.10's exception ends).
- **REC.16 Retired journals are deleted a day after hand-over** (Q.21).
  mgmt keeps the store's metadata (mode, `retiredAt`, incarnation). After
  that day the only copy of the old journal is in mgmt backups, so a mgmt
  restore from before the hand-over brings it back and believes the store
  is journaled. That is already wrong today in a smaller way (the restored
  journal is behind); under I, `tw-mgmt restore-fence` (T.17) must also
  mark every store whose object has handed over as retired again. The
  object knows (its own `mode` meta) and re-sends `retire` on its first
  append, which wins because its `after` is past the restored head; until
  then a journaled host must not replay it (V.15).
- **REC.16a Amended (Ross, 2026-12-10): keep retired journals 7 days**
  while ADR-056's cluster mode is experimental (its Gap 2), then a day.
  The only use of a retired journal is manual recovery (I.13a): nothing
  replays it automatically (I.12). A bad restore from the bucket shows up
  at the workload's next move or host loss, which can be days later, so a
  day would usually be gone by then; a week covers a weekly deploy or
  move cycle. Cost: mgmt database space, at most `StoreMaxBytes` (1 GiB)
  per D1 store and the live size per KV store, and sealed tenant data in
  mgmt for a week longer than G.2 wants. Retention doesn't affect mgmt
  restores (REC.16) or downgrades (REC.17).
- **REC.17 Downgrade guard.** An older tw-mgmt doesn't know retired
  journals: it would serve a frozen journal to a journaled host and accept
  appends on top of it. So the first `retire` on a store raises the
  store's `MinBinary` (`mgmt/migrations.go` `SchemaStatus.MinBinary`,
  today set by contract migrations) to the release that introduced
  retire. An older tw-mgmt then refuses to open the store
  (`version_skew`), as after a contract migration, rather than serve
  stale data. Older hosts are already safe against a newer mgmt: their
  appends and reads of a retired store get `store_replicated`, which the
  old `store.js` treats as an error (fail closed), V.14.

## Alternatives considered

Nine options were weighed across four critique rounds; the analysis, with
the numbered claims, and the comparison table are in
[notes/platform-stores-off-mgmt.md](../notes/platform-stores-off-mgmt.md)
(§4, §7). In one line each, with the verdict's claim:

- **A. Host-local stores plus periodic snapshots to an object store.**
  Cheapest; honest only as an opt-in for data an app can afford to lose,
  not as the default for D1 or KV (A.19). Not built (REC.5).
- **B. A fenced journal in an object store; mgmt issues only epochs and
  keys.** Meets the goals with RPO 0, at the cost of a mandatory object
  store for multi-host, the store's write latency and a new class of
  backend correctness risk (B.32, B.32a). The recommendation before ADR-056
  shipped (REC.1–REC.4a); kept on record as the design for a bucketless
  multi-host install, which no install asks for yet (REC.9).
- **C. A separate journal service with lease-fenced appends.** Removes mgmt
  from the path at the cost of a second control-plane-like service (C.18);
  the fallback only if an object store were unacceptable, and then B with a
  Postgres log is preferred (REC.4, REC.4a).
- **D. Peer-host replication (the lease holder streams to a follower).**
  Lowest write latency and fastest takeover, highest complexity, no backup
  story of its own (D.15). Rejected for now (REC.7).
- **E. DO-storage WAL or page shipping (the RFC's backup, for all DOs).**
  The right long-term answer for tenant DOs and Workflows, and the wrong one
  for taking mgmt off the platform-store path (E.14). Pursued separately
  and became ADR-056 (REC.6, REC.13).
- **F. Row-level change capture instead of statement replay.** Not now;
  entries are versioned, so a row-image format can be added if workerd
  exposes a hook (F.5).
- **G. Hybrid, per-binding durability classes.** Worth it only for a
  measured write-bound app; if a class is ever built, `async` rather than
  `snapshot` (HY.4, HY.5). Not built (REC.5).
- **H. A consensus log embedded in the hosts.** The strongest option for
  RPO 0 without an external store, and more machinery than B for the
  install sizes tailworks targets (H.6). Not recommended now.
- **Doing nothing (ADR-044 everywhere).** Keeps mgmt on every tenant write
  and makes a replicated workload's stores durable twice (T.21); rejected
  by the principle above.

## Consequences and residual risks

- **Two durability stories**, stated per install shape in
  [INSTALL.md](../../INSTALL.md#what-is-durable-where): with a bucket, RPO 0,
  restore on any host on the bucket and automatic failover for workloads
  with tenant DO classes; without one, the ADR-044 journal, host-local DO
  storage and manual backup (ADR-012 as amended).
- **mgmt leaves the per-write path** of replicated stores (G.1) and stops
  holding their plaintext (G.2). It keeps store metadata, leases, epochs,
  audit, Queues (R.1) and the retired journal for 7 days (REC.16a), which
  is sealed tenant data in mgmt for a week longer than G.2 wants.
- **Given up for replicated stores:** encryption at rest by tailworks and
  crypto-shred on delete; the bucket's encryption at rest is what protects
  them (I.15, Q.17, Q.18; ADR-056 Gap 4).
- **Inherited from cluster mode:** a bucket stall exits the whole workerd,
  stateless Worker included ([#696](https://github.com/rosskukulinski/tailworks/issues/696), measured at about 11 s); a
  crash waits out a 20 s node lease ([#697](https://github.com/rosskukulinski/tailworks/issues/697)); on macOS the
  replicated path pays `F_FULLFSYNC` per commit ([#695](https://github.com/rosskukulinski/tailworks/issues/695)). The mode
  is experimental upstream (ADR-056 Gap 2), which is why retired journals
  are kept a week rather than a day.
- **Downgrade guard:** the first `retire` raises the store's `MinBinary`
  (REC.17), so an older tw-mgmt refuses the store (`version_skew`) rather
  than serve a frozen journal.
- **The journaled mode is not legacy.** Replica groups, microVM-tier and
  pre-cluster workloads keep the journal (REC.10, I.16, T.23), and so does
  every install without a bucket, where D1's replay stays inexact: `tw
  deploy` warns when a migration uses non-deterministic SQL and the
  database stays in the journal, and docs/d1.md says a rebuild re-evaluates
  it (Q.15, decided 2026-12-13,
  [#915](https://github.com/rosskukulinski/tailworks/issues/915)).
- **Dropped:** step 3a, automatic failover of KV/D1-only workloads (Q.19,
  revised 2026-12-11). Such a workload is not self-fenced (ADR-028 §3 counts
  only tenant DO classes), so an operator moves it (`tw deploy --replace`,
  `tw host drain`) and its stores follow through the bucket.
- Lesson: an options document of 1,800 lines could not tell a reader what
  was decided from its index row. The decision now leads and the analysis
  follows in the notes (issue #920); TEMPLATE.md makes that the rule.

## 9. Open questions for Ross

- **Q.1** Is an S3-compatible object store an acceptable hard requirement
  for multi-host installs (B.21), given R2 already needs one? If not, REC.4.
- **Q.2** Queues: accept that they stay in mgmt for now, or start the
  consumer-hosted broker design (R.1) in parallel?
- **Q.3** Is it acceptable that the lease holder holds the store data key
  (X.5)? Today it holds the plaintext but not the key.
- **Q.4** `tw kv key put/get/list` would need a running deployment (B.26).
  Acceptable, or should mgmt keep a direct admin path to the object store
  (mgmt then needs the backend credentials and the key, and is back on an
  operator data path)?
- **Q.5** Do you want durability classes (Option G, HY.1) at all, ever? Or is "RPO 0,
  use a Durable Object for write-heavy data" the product line?
- **Q.6** Per-epoch keys (X.6): worth the custody complexity so a host
  that lost a workload can't read its later data?
- **Q.7** Should the ADR-028 30 s fence be revisited for workloads whose
  only state is platform stores plus `fence: never` classes? Under B their
  stores don't need it.
- **Q.8** Object names carry tenant and workload IDs (B.3), like R2 blobs.
  Fine, or HMAC them?
- **Q.9** With mgmt's database no longer at risk, keep the 1 GiB per-store
  limit (D1's own) or make it an operator setting?
- **Q.10** Should a mgmt backup restore still roll tenant data back (B.23)?
  Under B it doesn't; that is a change in what "restore mgmt" means.
- **Q.11** Stale reads under a partition are unbounded today and under
  every option (X.11a). Accept that as "fail static", or add a `maxStale`
  cap after which a cut-off holder refuses reads?
- **Q.12** Fallback when there is no usable object store: B with a
  Postgres log written by hosts directly (B.33, every host holds the
  database credential) or C's journald (one more service, but it can check
  each caller's identity)?
- **Q.13** Should hosts get lease-scoped backend credentials (X.16) so a
  compromised host can't list or delete other tenants' logs? It puts a
  credential-minting secret in mgmt and works only on backends with STS-
  style credentials.
- **Q.14** Garage: tell Garage users B needs a different store (or
  B.33), or wait for Garage to ship a conditional create?
- **Q.15** D1 in replicated workloads: replicas hold different values for
  non-deterministic SQL today (T.9a). Refuse or warn on the combination
  until row capture (F) exists, or document it?

- **Q.16 (2026-12-10)** Hand-over on by default once a bucket is set, or
  behind a flag for a release first (REC.14)?
- **Q.17** Replicated stores lose tailworks' own encryption at rest
  (I.15): accept bucket server-side encryption, as for tenant DOs and R2
  blobs, or require per-tenant encryption before this ships (ADR-056 Gap
  4)?
- **Q.18** Deleting a replicated store no longer crypto-shreds; the
  bucket's own retention and backups keep deleted data. Acceptable, or
  keep a per-store key for replicated stores too (which needs a page-level
  hook workerd doesn't have)?
- **Q.19** Fail over KV/D1-only workloads automatically too? #786 moves
  only workloads with tenant DO classes; with I their stores need it as
  much.
- **Q.20** Move the R2 index next, by having the sweep ask the holder's
  `Store` object (T.26), or leave it journaled?
- **Q.21** Keep retired journals until the store is deleted (a mgmt
  restore from before hand-over can still replay, I.21), or delete them
  after a grace period to reclaim mgmt's database?

**Decisions (Ross, 2026-12-10).**

- **Q.16:** on by default (REC.14a).
- **Q.17:** yes, the bucket's server-side encryption, as for tenant DOs
  and R2 blobs (I.15).
- **Q.18:** yes, delete no longer crypto-shreds replicated stores (I.15).
- **Q.19, revised 2026-12-11 (Ross): no.** A KV/D1-only workload isn't
  self-fenced (ADR-028 §3 counts only tenant DO classes), so a partitioned
  old host would keep serving, and keep owning its stores in the bucket,
  next to an automatically moved copy. That goes against ADR-056's decision
  that stateless workloads aren't failed over automatically. Fencing such
  workloads would cost them availability during an mgmt outage, so they
  keep ADR-056's rule: an operator moves them (`tw deploy --replace`,
  `tw host drain`), and their stores follow through the bucket. REC.11a
  step 3a is dropped. The first answer was: yes, fail over KV/D1-only
  workloads automatically too
  (REC.11a step 3a).
- **Q.20:** yes, move the R2 index next (REC.11a step 5a).
- **Q.21:** first answer "a day", revised the same day to **7 days while
  cluster mode is experimental, then a day**, with a recovery command and
  a downgrade guard (REC.16a, I.13a, REC.17).
- **Q.15 (decided 2026-12-13, [#915](https://github.com/rosskukulinski/tailworks/issues/915)): (b), warn and document.**
  `tw deploy` warns, once per database, when a D1 migration uses SQL that
  SQLite evaluates at run time (`CURRENT_TIMESTAMP`, `random()`,
  `datetime('now')`, …) and the workload's host has no DO bucket, so the
  database stays in mgmt's journal; `docs/d1.md` states that a rebuild
  re-evaluates such SQL. Refusing (a) would break wrangler projects whose
  schemas use `DEFAULT CURRENT_TIMESTAMP`; documenting alone (c) leaves the
  operator to find out at the first rebuild. With a bucket the question
  does not arise: replicated DO storage is restored page by page (I.18).
  Recorded in [ADR-038](038-d1-databases.md) as amended.

## 10. To verify before accepting

- **V.1** Measure append latency today (host → mgmt with SQLite and with
  Postgres) against a conditional PUT to a LAN MinIO and to one cloud
  object store, p50 and p99, single writer and 8 concurrent.
- **V.2** Conditional PUT (`If-None-Match: *`) and read-after-write LIST on
  each backend we'd claim (MinIO, Garage, SeaweedFS, AWS S3, Cloudflare R2,
  `fs`), at the versions we'd document, as an automated conformance test.
- **V.3** The barrier rule under fault injection: two hosts, one
  partitioned, forced takeover, replicas, lost PUT responses, GC racing a
  stale writer (B.12). An e2e-placement scenario per case.
- **V.4** Snapshot time and write stall for a 1 GiB D1 database (X.14).
- **V.5** workerd's on-disk layout, journal mode and locking on the pinned
  version, if E is pursued.
- **V.6** Suspend: put a host to sleep longer than `T_gc` and the lease
  TTL during a forced takeover, wake it, and check that no acknowledged
  write is lost (B.12a/B.12b) and that the ADR-028 fence (T.18) behaves.
- **V.7** Lost tail: delete the newest log objects behind hostd's back
  and check the next holder degrades rather than serves (B.13b).
- **V.8** Restore drill: restore mgmt from a backup older than a store's
  creation and check reconciliation holds the orphan (B.23a).
- **V.9 (2026-12-10)** Write latency, p50 and p99, of a KV put and a D1
  insert: journaled (host → mgmt) against replicated (gated commit) on the
  same LAN bucket, single writer and 8 concurrent.
- **V.10** T.28: D1 (with `random()`, `datetime('now')`, migrations) and KV
  written through their bindings in cluster mode, then the workload moved
  and killed (`kill -9`); every acked write and byte-identical tables on
  the new host. Add it to `e2e-do-cluster`.
- **V.11** Hand-over under faults: crash between mgmt's retire and the
  object's switch, two hosts racing the retire, a retire against a moved
  lease.
- **V.12** The stale-journal guard: `--force-takeover` of a handed-over
  workload to a host without the bucket starts its stores degraded, never
  with the frozen data.
- **V.13** Re-seed (I.13) of a 1 GiB D1 database, then a bucketless move:
  the data matches.
- **V.14** `make e2e-upgrade` from a release with journaled stores: stores
  hand over on first start, nothing is lost, and a downgrade refuses
  rather than replays a retired journal.
- **V.15** Restore drill under I: hand a store over, wait past the day,
  restore mgmt from a backup taken before the hand-over, then (a) the
  holder's first write re-retires the journal and nothing is lost, and
  (b) a `--force-takeover` to a bucketless host before that write starts
  the store degraded, not with the restored journal.
- **V.16** Downgrade: hand a store over on release N, then start tw-mgmt
  N−1 against the store (refuses with `version_skew`) and tw-hostd N−1
  against mgmt N (its writes to the store fail; it never serves the
  frozen journal).
- **V.17** `recover --from-journal` within the 7 days restores exactly the
  hand-over state, and after the journal is deleted it refuses with a
  pointer to mgmt backups.
