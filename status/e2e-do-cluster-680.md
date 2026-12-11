Last update: 2026-11-29 20:45 PT. #680: `make e2e-do-cluster`, workerd cluster mode against RustFS (test fixture only); all items pass or skip with a reason.

# e2e-do-cluster-680

Issue [#680](https://github.com/rosskukulinski/tailworks/issues/680), follow-up
to spike #297 and the design note `docs/design/adr/056-do-replication.md` (PR #396,
not merged into this branch).

## What's built

`e2e/docluster/` (build tag `e2edocluster`), `make e2e-do-cluster`, a nightly
matrix entry (the suite takes about 2 minutes), a row in AGENTS.md's "Also run"
table and a `go vet` line in `make lint`. Test code only. No hostd, mgmt or
production change.

- **Fixture.** RustFS `rustfs/rustfs:1.0.7`, pinned by index digest, in
  Docker (`RUSTFS_IMAGE` overrides). It's a test fixture only, pulled by
  this suite and nothing else. No `tw`, hostd, mgmt or release dependency.
  Without Docker every case skips with a message saying why.
  `TW_DOC_S3_ENDPOINT` (+ `_KEY`, `_SECRET`) points the suite at an
  S3-compatible server someone else runs (for the cross-machine latency
  figure). The cases that pause the server then skip.
- **workerd.** The pinned binary from `node_modules` (1.20261121.1), run
  directly with a hand-written cluster config: one bucket prefix per test,
  loopback cluster address, `unsafeTimeDivisor` 4 (`TW_DOC_DIVISOR`). The
  config file is byte-identical for every instance. The per-instance
  values come from flags and the environment: `-S http=<fd>`,
  `-d do-storage=<dir>`, `AWS_ENDPOINT_URL` and `TW_INSTANCE` (a
  `fromEnvironment` binding).
- **Workload** (`testdata/worker.js`). One SQLite DO class with a facet,
  loaded through a Worker Loader. That's the root-plus-facet shape every
  tailworks DO has. It also has an alarm and a stateless route. Each
  response names the instance that ran it.
- **Fault proxy** (`proxy_test.go`). An HTTP reverse proxy between each
  instance and RustFS. It keeps the Host header, so SigV4 still holds. It
  logs every bucket request and can fail (503), stall, or *hold* the
  requests a rule picks. A held request is delivered later even if the
  client has gone, which is how late frames from a partitioned owner reach
  the bucket.

## Results per issue item

All figures are on an Apple M5 Pro, with RustFS in OrbStack on the same
machine. "div" is `unsafeTimeDivisor`.

1. **Bucket requirements: pass. RustFS is fit for the job.**
   `TestBucketRequirements`:
   - `If-None-Match: *` creates once, and the second create gets 412.
   - `If-Match` with the current ETag replaces the object. A stale ETag
     gets 412 and the object is unchanged. `If-Match` on a missing key
     gets 404 and creates nothing.
   - 16 racing conditional creates, over 5 rounds, have exactly one
     winner. 16 racing `If-Match` replaces also have exactly one winner.
   - ListObjectsV2 with `max-keys` and continuation returns 25 keys in 3
     pages, in order.
   - DELETE works, and a create after a delete succeeds.

   workerd's own startup probe passes against it too. The probe is visible
   in the bucket log: `v1/nodes/<id>.probe`, `If-None-Match` twice (200,
   then 412), `If-Match` good then stale (200, then 412), then DELETE.
2. **Ack means durable: pass.** `TestAckIsDurable`:
   - 40 acked writes plus a facet write, then `kill -9`.
   - A fresh instance on an empty disk serves all of them about 6.9 s
     after the kill. That's at div 4, where the lease is 5 s.
   - The restore logs `recovers 1: bucket up to 47, 2 databases`.
3. **Failed commit: pass.** `TestFailedCommit` fails only the log PUTs.
   Leases and reads still pass.
   - The write fails with 500 after about 3.8 s. workerd retries the log
     PUT with backoff: attempts at 0, 0.25, 0.75, 1.75 and 3.75 s.
   - The next read (42 ms) shows the earlier state. That request reopened
     the object *on the same instance* with an epoch bump (`epoch 2
     recovers 1`), restored from the bucket.
   - The object takes writes after the bucket heals.
   - A fresh instance after a kill serves the write made after recovery.
4. **Partition, not kill: pass for the bucket half, skip for the ADR-028
   half.** `TestPartitionNotKill`:
   - Setup: two instances, a writer through each, owner `a`.
   - `a`'s proxy first holds one log upload (a commit in flight), then
     every request. Nothing is killed.
   - `a` exits on its own 2.6 s after the cut (div 4): `leaving the
     cluster: its lease cannot be kept: renewal timed out`.
   - `b` acks its first write 5.1 to 7.7 s after the cut. Every write `a`
     acked finished before `b`'s first ack. Across 3 runs there was no
     window with two acking owners.
   - The held requests were then delivered: 1 log upload, 1 snapshot and
     1 lease renewal reached the bucket late, all with status 200.
   - None of `a`'s unacked post-hold writes show up, either on `b` or on a
     third fresh instance restored from the bucket. All 268 to 300 acked
     writes are present.
   - `TestPartitionFenceAgreesWithADR028` skips. mgmt's lease and hostd's
     self-fence agreeing with the node lease needs cluster mode in hostd.
5. **Alarms and facets across a takeover: pass.**
   - `TestAlarmAcrossTakeover`: an alarm due 1.5 s out is set on `a`, then
     `a` is killed. `b` runs it about 6.2 s after the kill (div 4) without
     any request to the object. The bucket log shows `v1/alarms/<a's
     node>/…` moved to `b`'s node, then the claim.
   - `TestFacetAcrossTakeover`: the root and the facet databases move
     together across two takeovers, and the facet takes writes on each new
     owner.
6. **Multi-instance routing: pass for one cluster with two instances.**
   `TestRouting`:
   - A request that comes in on the non-owner runs on the owner, and
     writes through it land in the owner's object.
   - On SIGTERM the owner exits in 1.3 s, and the peer serves the object
     49 ms later. That's well inside the 5 s lease.
   - Whether tailworks runs several replicas of *one workload* in one
     cluster is a hostd design question that this suite doesn't answer.
7. **Latency: local figure measured. A cross-machine figure is still
   needed.** `TestCommitLatency`, n=200 sequential writes to one object,
   against a stock local-disk workerd running the same Worker:

   | | local disk p50 / p95 / p99 | cluster p50 / p95 / p99 | log PUT p50 | own.json GET p50 |
   |---|---|---|---|---|
   | 0 B row | 0.21 / 0.41 / 0.47 ms | 10.9 / 26.6 / 114 ms | 5.1 ms | 0.53 ms |
   | 16 KiB row | 0.23 / 0.53 / 1.2 ms | 13.7 / 22.8 / 113 ms | 6.5 ms | 0.80 ms |

   - Sequential writes: 206 log PUTs and 207 own.json GETs for 205 writes,
     so one PUT and one GET per commit, as the note says.
   - About 5 to 6 ms of each commit's p50 is in neither the PUT nor the
     GET. That time is spent inside workerd. A candidate is the local
     `.log` cache write before the upload; it isn't verified.
   - Group commit, 4 writers: 2 writes per upload, 82 writes/s, p50 35 ms.
   - Group commit, 16 writers: 8 writes per upload, 197 writes/s, p50
     83 ms.
   - These are loopback figures. Rerun with `TW_DOC_S3_ENDPOINT` pointed
     at a bucket on another machine on the tailnet for the figure the
     design note needs.
8. **Bucket outage: pass for the process half, skip for the hostd and
   `tw status` half.** `TestBucketOutage` pauses RustFS with
   `docker pause`:
   - div 1 (real timings): workerd exits with status 1 11.2 s into the
     outage, with `renewal timed out`. The stateless route answered until
     11.15 s and then went down with the process.
   - div 4: exits at 3.0 s.
   - Once the bucket is back, an instance restarted on the *same* disk
     serves all acked writes, but only 17.4 s after its start (6.1 s at
     div 4). It waits out the dead process's node lease.
   - The hostd and `tw status` subtest skips, because it needs the hostd
     integration.

Also covered: `TestPreClusterDataRefused`. A data directory written by a
non-cluster workerd is refused at startup with exit 1: `<dir>/tw-wl-Obj holds
Durable Objects from before cluster mode, which the cluster would replace: move
them away`.

## Against the design note (#396)

Confirmed:
- An ack is a bucket PUT plus a re-read of own.json.
- A failed commit breaks the gate and the object restores.
- After a crash, a peer takes over once the lease runs out.
- A bucket stall ends the process, stateless Worker included (Gap 1).
- Pre-cluster data directories are refused.
- One config works across instances, with per-instance values from flags
  and the environment.
- `unsafeTimeDivisor` shortens takeovers and stalls proportionally.

Differs or adds:
- **The exit comes later than "~8 s".** A full bucket stall ends the
  process 11.2 s in at real timings, and 2.6 to 3.0 s at div 4.
- **A restart after a crash or outage waits out a lease even on the same
  disk.** The new process is a new node, so the dead one's objects (and
  alarms) wait for its lease: 17.4 s at real timings. Only a clean
  SIGTERM avoids that (handoff in under 1.5 s). So when hostd restarts a
  crashed workerd, its DOs are unavailable for about a lease, not just
  for the restart.
- **The failed write never came back.** The note says a failed commit
  "may become durable" through a later upload. In both runs (bucket still
  failing, and bucket healed before the next request), the next request
  reopened the object on the same instance with an epoch bump and dropped
  the failed frames. "May have run" is still the right contract, but the
  common path discards the write.
- **Late writes from a fenced owner reach the bucket.** That includes a
  log frame, a snapshot and its own node-lease renewal (`If-Match`
  succeeded), all after the successor took over. None were read. The late
  lease renewal was harmless here. Whether a delayed renewal can ever
  extend a dead node's lease, and so delay alarm adoption, is not tested.
- **The log PUT has its own retry budget.** About 3.8 s of retries before
  the write fails. That's latency a client sees on a flaky bucket before
  it gets an error.
- **The bucket layout has more than the note lists:**
  - `v1/deploy/catalog.json`, read at startup
  - `v1/nodes/<id>.json`, the leases, plus a `.probe` key
  - `v1/do/<ns>/<actor>/{own.json, log/<epoch>/<seq>, snapshot/<epoch>/<seq>}`
  - `v1/alarms/<node>/…`, an alarm index per node that a peer moves to
    itself on adoption

  Old logs are deleted after a snapshot, even while uploads are failing.
- **About 5 to 6 ms per commit is local overhead** beyond PUT and GET
  (macOS, loopback bucket). It's unexplained.

## Commands run

- `make e2e-do-cluster`: PASS in 115 s. 10 tests pass, 2 skip with
  reasons (hostd and `tw status`, ADR-028).
- `go test -tags e2edocluster -count=3 -run 'TestPartitionNotKill|TestFailedCommit'`:
  PASS.
- `bin/lint/staticcheck -tags e2edocluster ./e2e/docluster/...` (darwin and
  `GOOS=linux`): clean.
- `make changes-check`: ok (no upgrade-relevant paths).
- `make lint test` after merging origin/master (already up to date at
  6387401): PASS, exit 0.

## Gaps and next steps

- Item 7: the cross-machine figure (`TW_DOC_S3_ENDPOINT` at a RustFS on
  another tailnet machine).
- Items 4 and 8, second halves: need cluster mode in hostd. That's the
  phase-1 integration, not this suite.
- The suite runs a single workerd version. Each workerd bump should run
  `make e2e-do-cluster` (the AGENTS.md row says so).
