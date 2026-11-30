Last update: 2026-11-30 PT. First opt-in hostd integration of workerd's cluster mode (replicated DO storage, ADR-056); the two skipped `e2e-do-cluster` cases now run against real tw-mgmt + tw-hostd and pass.

# do-cluster-hostd

Follow-up to #680 / PR #690 (`e2e-do-cluster`) and the design note ADR-056
(`docs/design/adr/056-do-replication.md`, PR #396). Operator doc:
`docs/do-replication.md`.

## What's built

- **Config.** `tw-hostd -do-bucket s3://bucket[/prefix]`,
  `-do-bucket-endpoint`, `-do-bucket-region`, `-do-bucket-credentials <0600
  file>` (`hostd/dobucket/config.go`), and `-do-cluster-time-divisor` for
  tests. `tw up --do-bucket …` passes them through and keeps them in
  tw.json (the credentials file's path only; `cmd/tw/up_dobucket.go`). Each
  workload's prefix is `<prefix><tenant>/<workload>/`.
- **When a workload replicates** (`hostd/docluster.go`
  `doClusterSetup`): a bucket is configured, the workload has Durable
  Objects (classes, D1/KV stores, Workflows: `gen.HasDurableObjects`), it
  runs in the process tier, and its DO directory has no objects from before
  cluster mode (`preClusterObjects`, the same test as workerd's
  `claim_directory`). Otherwise it stays on local disk, and with a bucket
  configured it reports `local` with the reason. With no bucket, gen emits
  no cluster section, nothing starts and the heartbeat is unchanged.
- **Config generation** (`hostd/gen/cluster.go`): one `cluster = (...)`
  line in config.capnp: the bucket, `bucketOptions` pointing at hostd's
  proxy with the proxy's own credentials, loopback `address`, a random
  per-instance `key`, `stopTimeoutMs = 3000`, and `unsafeTimeDivisor` only
  in tests. The address is set per start with `--cluster-addr`
  (a free loopback port), plus `--verbose` so takeovers and handoffs are in
  workerd.log.
- **Loopback S3 proxy** (`hostd/dobucket/proxy.go`), one per instance:
  checks workerd's SigV4 signature against credentials minted for that
  proxy, refuses (403) any key, listing prefix or bucket outside the
  workload's scope, re-signs with the bucket's credentials
  (`hostd/r2/sigv4_proxy.go` exports the existing signer), streams bodies,
  tracks the bucket's health, and probes it. Closed when the instance
  stops, which cancels uploads in flight.
- **Proxy allowlist (review fix).** The proxy signs with the bucket's own
  credentials, which reach every tenant's prefix, so a path check alone let
  a compromised workerd copy another tenant's object into its own scope
  (`x-amz-copy-source`, UploadPartCopy) or widen access (ACLs, bucket
  `?policy`). It now forwards only what workerd's cluster client sends
  (checked in `server/cluster/client.rs` and `s3.rs` at the pinned tag):
  GET, HEAD, PUT and DELETE on keys with no query string, and GET
  ListObjectsV2 on the bucket (`list-type=2` required, only the
  ListObjectsV2 parameters, `prefix` in scope). Any `x-amz-*` header other
  than the signing headers and `x-amz-meta-*` is refused, not stripped.
  Request headers are forwarded from an allowlist (content headers,
  conditionals, Range, `x-amz-meta-*`). Keys with `\`, NUL or equal to
  `<scope>/..` are refused. POST and multipart are refused: only workerd's
  `bucket` service uses multipart, and tailworks never configures one.
- **Sandbox.** The process gains one loopback connect (the proxy) and one
  loopback bind (its cluster address) under Seatbelt and Landlock; nothing
  else. The e2e runs under Seatbelt on macOS (`-sandbox auto`).
- **Stop and fence.** A cluster instance gets SIGTERM and up to 5 s before
  SIGKILL (`doStopWait`; workerd exits by ~2.3 s with `stopTimeoutMs`
  3000). ADR-028's self-fence and every undeploy/redeploy already stop via
  SIGTERM, so objects are handed back to the bucket at once.
- **Bucket outage** (`doClusterExit`, hooked into `restart.go`): an exit
  whose log says `leaving the cluster: …` (or `cluster: …`), or that
  follows bucket failures seen by the proxy, marks the workload
  `bucket_unreachable` with workerd's line and the last bucket error, then
  probes the bucket every second and restarts workerd as soon as it
  answers. A healthy restart reports `replicated` again. Any other exit
  keeps the usual crash backoff.
- **Reporting.** hostd's `WorkloadStatus.DOReplication` (local `tw status`
  prints a line for `local` and `bucket_unreachable`), the heartbeat's
  `DeploymentReport.doReplication`, and `Deployment.doReplication` in
  `GET /v1/deployments/{id}` (linked `tw status` lists a workload whose
  bucket is unreachable). mgmt keeps it in a new table
  `deployment_do_replication` (expand-only migration
  `202611301640_deployment_do_replication.sql`, `mgmt/doreplication.go`),
  written only when it changes.

## Design decisions

1. **Credentials: the loopback proxy, not `aws_credentials_file`.** Any way
   of giving workerd the bucket's credentials (config, environment, a
   file) puts them in the tenant's process: a workerd compromise would get
   every tenant's objects in a shared bucket, and the sandbox would need
   egress to the bucket's address (Landlock can only pin ports, so
   effectively any host on 443). The proxy keeps them in hostd, scopes each
   workload to its prefix, needs one loopback port in the sandbox, and is
   the fence point hostd controls. It turned out small (~250 lines) because
   hostd already had a SigV4 signer and verifier (`hostd/r2`).
2. **Stable node identity: not supported by workerd 1.20261121.1.** Every
   process gets a random id (`server/cluster.rs` `new_node_id`); there is no
   config or flag for it. Measured under hostd: after `kill -9`, hostd
   restarts workerd in 0.3 s and the stateless route answers then, but the
   object answers 17.7 s later (the dead id's node lease). Recorded in
   docs and #697. hostd could release the dead node's lease through its
   proxy, but that depends on workerd's private bucket layout, so it needs
   an upstream contract first.
3. **Gap 1: accepted for this opt-in first version, not split.** Splitting
   stateful namespaces into a second workerd means splitting gen's config,
   supervising two processes per instance, and routing the platform
   worker's DO bindings (facets, `Host_<Class>`, `NS_<Class>`) across a
   process boundary: much larger than this PR. Documented as the first
   known limit in docs/do-replication.md and the changes fragment; follow-up
   #696. Measured: the stateless route stops ~11.8 s into a full stall.
4. **Outage reaches `tw status` through the heartbeat** (a new optional
   field) and a small table in mgmt, so it shows from any mgmt replica and
   in GET /v1/deployments/{id}. The deployment's `status` is not changed
   (no new enum value for every status consumer to learn).
5. **A separate `-do-bucket`, not the R2 `-r2-backend s3` bucket.** ADR-056
   Q7 suggests reusing the R2 bucket under another prefix. A separate flag
   keeps the two opt-ins independent (an install can replicate DOs without
   moving R2 blobs, or the reverse) and gives DO replication its own
   credentials; pointing both at one bucket with different prefixes works.
6. **Per-instance cluster key, loopback address.** Each workload is a
   one-member cluster per host; peers on other hosts never connect (their
   advertised loopback addresses are unreachable), which ADR-056 Q6 asks
   for.
7. **`stopTimeoutMs` 3000.** Requests wait at the gate while a deploy stops
   the old workerd, so a short handoff matters; idle objects hand off in
   milliseconds.

## Against ADR-056

Confirmed:
- Two fences in series work as described: hostd's self-fence (FenceAfter
  30 s) SIGTERMs workerd, which hands objects off, and the takeover host
  serves them 90 ms after it is reachable, with every acked write.
- hostd as a loopback S3 proxy (Q6 option 2) is practical and is what this
  builds on.
- A lone instance hands off on SIGTERM; no peer is needed (2.3 s with
  `stopTimeoutMs` 3000, 5.0 s with the default 8000; the next instance
  serves in ~45 ms).

Differs:
- **The recommendation's second condition** ("don't turn it on for a
  workload's stateless Workers until Gap 1 is solved") is not met: this
  version replicates any workload with Durable Objects, stateless Worker
  included, and documents the outage behaviour instead (decision 3).
- **Data now follows a move.** With a bucket, a workload's DO data moves
  with the lease (all 249 acked writes on the new host). #565's discard on
  a move back is harmless (the directory restores from the bucket).
- **Q7 multi-host row** uses the R2 bucket; this uses its own flag
  (decision 5).

## Results

All on an Apple M5 Pro, RustFS in OrbStack on the same machine, real
timings (divisor 1), Seatbelt sandbox.

- `TestBucketOutage/hostd_and_tw_status`: hostd reports
  `bucket_unreachable` 11.9 s into the pause, as workerd exits with
  `leaving the cluster: its lease cannot be kept: renewal timed out`; mgmt
  shows it 2.6 s later; the stateless route last answered 11.8 s in. On
  unpause, `replicated` again 0.4 to 0.7 s later. The object then answered
  in 0.1 s after a 23 s outage, and 8.2 s after a 19 s one: an outage
  shorter than the 20 s node lease leaves the dead process's lease to wait
  out, as a crash does.
- `TestPartitionFenceAgreesWithADR028`: h1 cut off from mgmt at t0; its last
  ack at t0+27.8 s (fence at 30 s); takeover deploy accepted at t0+43.3 s,
  h2 reachable at t0+45.9 s, the object answered 0.09 s later; 242 to 249
  acked writes per run, all on h2, none acked by both; h1 revoked, not
  resumed, after reconnecting.
- `TestHostdRedeployAndCrash`: a blue/green redeploy on the same DO
  directory serves the object 76 to 99 ms after it is active, with every
  write; a `kill -9` costs 17.7 to 18.7 s for the object (above).
- `TestHostdPreClusterStaysLocal`: a workload written before the bucket
  stays `local` with the reason, keeps its data, writes nothing to the
  bucket.
- `TestStopHandsOffWithoutPeers` (direct workerd): above.

## Commands run

After merging origin/master (ADR-056 landed):

- `make lint`: PASS.
- `make test`: one run had 2 failures under load (load average ~5),
  `netd TestKeepEarlyAnswerNoAnswer` and `hostd TestFenceClosesOpenWebSockets`
  (no bucket involved). Both pass alone, 3× each with `-race`.
- `make e2e-do-cluster`: PASS in 285 s, 17 tests, none skipped (Docker,
  RustFS 1.0.7, Seatbelt).
- `make e2e-placement`, `make e2e-locks`: PASS (on mbp via mbp-test.sh).
- `make e2e-upgrade`, `make e2e-tw-upgrade`: PASS (mbp).
- `make test-pg`: PASS (local; mbp has no Docker).
- `make changes-check`: ok (protocol, schema-expand).
- Unit: `go test ./hostd/dobucket ./hostd/gen ./hostd ./mgmt ./cmd/tw`
  (new tests: proxy scope/signature/close, gen cluster section, setup
  decisions, store, tw up flags, status line).
- After the proxy allowlist fix: `go test ./hostd/dobucket` PASS
  (`TestProxyRefusesBucketTricks`: 20 refused shapes, each refused by the
  allowlist and none reaching the bucket, plus workerd's own shapes
  passing); `make lint` PASS; `make e2e-do-cluster` PASS in 277 s, 17
  tests, none skipped (workerd works through the allowlist).
- Not run: the cross-machine bucket (`TW_DOC_S3_ENDPOINT`) under hostd;
  the Landlock sandbox (Linux) path, covered only by the nightly run.

## Gaps and next steps

- #696 Gap 1 (split stateful namespaces, or upstream "degrade instead of
  exit").
- #697 crash restart waits out the node lease.
- Import of pre-cluster DO storage into the bucket (ADR-056 Gap 5).
- The microVM tier stays local.
- `tw backup` copies the host's local copy, which can be behind the bucket.

## Remote-bucket run (coordinator, 2026-11-30)

- I ran the full `e2e/docluster` suite against RustFS on another tailnet machine (`TW_DOC_S3_ENDPOINT`), so the hostd cases ran against a remote bucket.
  - Pass: every hostd case, among them `TestPartitionFenceAgreesWithADR028`, `TestHostdRedeployAndCrash`, `TestHostdPreClusterStaysLocal` and `TestStopHandsOffWithoutPeers`, plus the latency, takeover, alarm, facet and routing cases.
  - Skipped, as designed: the cases that pause the bucket.
- `TestBucketRequirements` failed on a second run against the same remote server, because it reused fixed key names in a bucket that persists. It's fixed: a remote endpoint now gets a fresh bucket each run. It passes twice in a row.
