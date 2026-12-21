# Replicated Durable Object storage (experimental)

By default a workload's Durable Objects live on the disk of the host that
runs it. If that machine is lost, so are they (back them up with
`tw backup`). When a workload moves to another host, its objects start
empty there.

With a bucket, tailworks replicates them instead. Every commit of a Durable
Object (classes, D1 and KV, Workflows) is in the bucket before its result
is released to the caller. An object restores from the bucket wherever it
runs next: after a crash, a fence, or a move to another host. So
`tw deploy --replace` and `tw host drain` move the workload without
`--force-takeover`, and mgmt moves it by itself when its host is lost
([below](#moves-and-automatic-failover)). This uses workerd's experimental
cluster mode. The design is
[ADR-056](design/adr/056-do-replication.md).

It is off unless you turn it on. Without a bucket nothing changes.

## Bring your own bucket

tailworks doesn't ship, bundle or run S3-compatible storage. You point it
at a bucket you run or rent:

- Cloudflare R2 or AWS S3,
- Google Cloud Storage, as `gs://` (below), or
- a self-hosted S3-compatible server that supports conditional writes
  (`If-None-Match: *` and `If-Match`). workerd checks this each time it
  starts and refuses a server that ignores them.

Give the bucket a lifecycle rule that aborts incomplete multipart uploads.
The bytes in it aren't encrypted by tailworks: rely on the bucket's
server-side encryption ([Encryption](#encryption)).

Each workload uses its own prefix, `<prefix>/<tenant>/<workload>/`. Every
host that may run the workload must use the same bucket, prefix and
endpoint URL: mgmt moves a replicated workload only between hosts whose
`-do-bucket` and `-do-bucket-endpoint` match.

## Which buckets work

Moving an object to a new host is safe only if the bucket lets exactly one
of several racing conditional writes win. workerd checks conditional writes
one at a time when it starts, which doesn't catch a server that lets two
racing writes both succeed. So tailworks checks the bucket itself:

- **`tw up --do-bucket`** checks a new or changed bucket before saving it,
  and refuses one that fails (`do_bucket_unsupported`,
  `do_bucket_denied`, `do_bucket_unreachable` in
  [errors.md](errors.md#do_bucket_unsupported)).
- **`tw doctor`** checks the saved bucket (`do_bucket`).
- **The host** checks it at startup (`tw-hostd -do-bucket`, and the host
  inside a single-process `tw up`). It won't start on a bucket that fails
  or refuses its credentials. If the bucket doesn't answer, it only warns,
  and replicated workloads wait for the bucket.

The check takes a second or two. It writes a few small objects under
`<prefix>/_tw-bucket-check/` and deletes them afterwards. It checks:

- that `If-None-Match: *` creates a key once and `If-Match` replaces only
  the version it names, with strong ETags;
- that of 8 racing writers, at most one succeeds, in 3 rounds of each kind;
- that `ListObjectsV2`, `GET` and `DELETE` work.

| Bucket | Status |
| --- | --- |
| Cloudflare R2 | Works. workerd's cluster mode is written against it. |
| AWS S3 | Works (conditional writes since 2024). |
| RustFS | Passes. It's the fixture of `make e2e-do-cluster` (pinned version in `e2e/docluster`). |
| Garage | **Doesn't work.** It accepts conditional headers and ignores them, and says it never will support them. It is fine as an R2 backend ([r2.md](r2.md)). |
| Google Cloud Storage | Works as **`gs://`**, with HMAC keys. Cloud Storage ignores `If-Match` and `If-None-Match` on a PUT, so the host agent turns them into its generation preconditions, as workerd's own Cloud Storage client does. As `s3://` it **doesn't work**, and the check says so. Tested against a fake of the XML API (`make e2e-do-cluster`), not yet against Cloud Storage itself. |
| MinIO, SeaweedFS, Ceph RGW, others | Run the check. Some releases of each have let two racing conditional creates both succeed, or have ignored `If-None-Match: *`. |

Whatever the server, the check passing is what counts. Run `tw doctor`
again after you upgrade the server.

### Cloudflare R2

1. Create a bucket, and an R2 API token with **Object Read & Write**
   permission on that bucket only.
2. Put the token's access key ID and secret in the credentials file (below).
3. Use `--do-bucket-endpoint https://<account-id>.r2.cloudflarestorage.com
   --do-bucket-region auto`.

### AWS S3

1. Create a bucket in the region your hosts are closest to. Add a lifecycle
   rule that aborts incomplete multipart uploads.
2. Give the credentials only the workload prefix:

   ```json
   {
     "Version": "2012-10-17",
     "Statement": [
       {"Effect": "Allow", "Action": "s3:ListBucket",
        "Resource": "arn:aws:s3:::my-bucket",
        "Condition": {"StringLike": {"s3:prefix": "tailworks/*"}}},
       {"Effect": "Allow", "Action": ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"],
        "Resource": "arn:aws:s3:::my-bucket/tailworks/*"}
     ]
   }
   ```

3. Use `--do-bucket s3://my-bucket/tailworks --do-bucket-region <region>`
   (the endpoint defaults to `https://s3.<region>.amazonaws.com`).

tailworks doesn't read instance roles or SSO sessions. For short-lived
credentials, have a timer write them to a new file and rename it over the
credentials file. tailworks rereads the file when it changes. With AWS CLI
v2, `aws configure export-credentials --format env-no-export` prints the
lines the file needs.

### Google Cloud Storage

1. Create a bucket, preferably in one region near your hosts, with
   Object Versioning off. Add a lifecycle rule that deletes incomplete
   multipart uploads.
2. Create a service account with the **Storage Object User** role
   (`roles/storage.objectUser`) on that bucket only, and an **HMAC key** for
   it (Cloud Storage → Settings → Interoperability).
3. Put the HMAC key's access ID and secret in the credentials file, as
   `AWS_ACCESS_KEY_ID=` and `AWS_SECRET_ACCESS_KEY=` lines.
4. Use `--do-bucket gs://my-bucket/tailworks`. The endpoint defaults to
   `https://storage.googleapis.com`, and the signing region to `auto`.

workerd still speaks S3, to the host agent's loopback proxy. The proxy
speaks Cloud Storage's XML API:

- an object's version is its generation (`x-goog-generation`), and the
  proxy reports it to workerd as the ETag;
- `If-None-Match: *` becomes `x-goog-if-generation-match: 0`;
- `If-Match` becomes `x-goog-if-generation-match: <generation>`;
- object metadata is `x-goog-meta-*`.

Service-account JSON keys and workload identity aren't supported: the host
agent signs with an HMAC key.

### A self-hosted server

Run it on a **different machine** from the hosts. A bucket on the same disk
is lost with that machine, and surviving that loss is the point of
replication. Use an unversioned bucket, pin the server's version, and give
tailworks a key that can reach only that bucket. Then run `tw up
--do-bucket … --do-bucket-endpoint http(s)://<server>:<port>`. If the
check fails, the error says which requirement the server missed.

## Turn it on

Put the bucket's credentials in a file only you can read:

```sh
cat > ~/.tailworks-do-bucket.env <<'EOF'
AWS_ACCESS_KEY_ID=...
AWS_SECRET_ACCESS_KEY=...
EOF
chmod 600 ~/.tailworks-do-bucket.env
```

Then:

```sh
tw up --do-bucket s3://my-bucket/tailworks \
  --do-bucket-endpoint https://<account>.r2.cloudflarestorage.com --do-bucket-region auto \
  --do-bucket-credentials ~/.tailworks-do-bucket.env
```

`tw up` keeps these in `tw.json` (the credentials file's path only, never
its contents). On a host that runs `tw-hostd` directly, the flags are
`-do-bucket`, `-do-bucket-endpoint`, `-do-bucket-region` and
`-do-bucket-credentials`. The credentials file is read again whenever it
changes, so short-lived credentials rotate without a restart. Replace it by
rename, not in place.

`tw status` says when a workload is not replicated. Each deployment's
`doReplication` field in `GET /v1/deployments/{id}` shows its state:

| State | Meaning |
| --- | --- |
| `replicated` | Every commit is in the bucket before it is acknowledged. |
| `local` | The host has a bucket, but this workload stays on local disk. `detail` says why. |
| `bucket_unreachable` | The bucket stopped answering, so the workload's workerd stopped serving its Durable Objects. Its stateless Worker keeps serving. workerd restarts once the bucket answers. |

## KV namespaces, D1 databases and R2 indexes

Without a bucket, every KV, D1 and R2 index write goes to mgmt's journal
before it is acknowledged, and a host rebuilds its copy from that journal
([ADR-044](design/adr/044-platform-stores.md)). With a bucket, KV
namespaces, D1 databases and R2 bucket indexes move off mgmt
([ADR-060](design/adr/060-platform-stores-off-mgmt.md)):

- **Each store hands over once.** The first time a store runs in a
  replicated workload, it catches up with mgmt's journal, then retires it.
  From then on a write is one transaction in the store's own Durable
  Object, in the bucket before it is acknowledged. mgmt is off the write
  and read path, and a D1 write runs once (no trial run first).
- **A new store** is created in mgmt's journal by its first write, and
  hands over on the next one.
- **The journal stays retired.** mgmt refuses to read or append it
  (`store_replicated`). A host without the bucket (after a
  `--force-takeover`, or with `-do-bucket` turned off) refuses the store's
  reads and writes rather than serve an old copy.
- **R2 bucket indexes** hand over too. An R2 object's bytes are where they
  always were (the `-r2-backend`: `fs` on the host, or `s3`, which you need
  for objects to follow a moving workload, [r2.md](r2.md)). `tw r2 object
  ls` and the `fs` backend's blob sweep ask the index on the workload's
  host; if it can't answer, the sweep deletes nothing.
- **Recovering from the retired journal.** mgmt keeps a store's retired
  journal for 7 days after the hand-over, then deletes it. Within that
  time, if a store's copy in the bucket is lost or wrong,
  `tw store recover <d1|kv> <name> --from-journal` rebuilds it from that
  journal on the workload's host. It then holds what it held at the
  hand-over, and every write since is gone. After the 7 days the command
  answers `store_journal_gone`; a backup of mgmt's database from before
  then still holds the journal. R2 indexes can't be recovered this way.
- **Going back to mgmt's journal.** `tw store rejournal <d1|kv|r2> <name>`
  rebuilds a handed-over store's journal in mgmt from its live copy (the
  workload must be running with the bucket; the store's writes wait while
  it runs). The store is journaled again and pinned there, so it doesn't
  hand over again; a host without the bucket then serves it from mgmt's
  journal. `tw store rejournal <kind> <name> --release` removes the pin.
  <a id="turning-the-bucket-off-for-stores"></a>To turn the bucket off for
  a workload, rejournal each of its stores first, then restart its hosts
  without `-do-bucket`. A store's journal holds at most 1 GiB.
- **Not handed over:** stores of a workload with replicas (the replicas
  share them through the journal), and stores in workloads that stay
  `local`. These keep journaling. While an older tw-mgmt replica is running (during an
  upgrade), stores keep journaling and try again a minute later.

## Encryption

tailworks doesn't encrypt what it writes to the bucket. workerd uploads each
object's pages compressed but readable, so anyone who can read the bucket
(or the workload's prefix) can read that workload's Durable Objects. As for
R2 blobs on an `s3` backend ([r2.md](r2.md)), encryption at rest is the
bucket's:

- **Cloudflare R2** encrypts every object at rest. Nothing to set.
- **AWS S3** encrypts every new object with S3-managed keys (SSE-S3) by
  default. To use your own AWS KMS key instead, make it the bucket's
  default encryption (SSE-KMS), and give tailworks' credentials
  `kms:GenerateDataKey` and `kms:Decrypt` on that key.
- **Google Cloud Storage** encrypts every object at rest. For your own
  Cloud KMS key, set it as the bucket's default key.
- **A self-hosted server**: turn on its encryption at rest, or put its data
  on an encrypted disk.

tailworks sends no encryption headers, so set encryption on the bucket, as
its default. Keys that must come with every request (SSE-C, customer-supplied
keys) can't be used.

Other things to know:

- **One key for every tenant.** All workloads on an install share the
  bucket and its encryption. The host agent's proxy keeps each workload
  inside its own prefix (below), but there is no per-tenant key, by design
  for now ([ADR-056](design/adr/056-do-replication.md#decisions-on-moves-and-failover-542)). Give the
  bucket's credentials and read access only to whoever may read every
  tenant's Durable Objects.
- **In transit.** The host agent talks to the bucket over HTTPS when the
  endpoint is `https://` (R2, S3 and Cloud Storage always are). workerd
  talks to the host agent's proxy over loopback.
- **On the host.** Each host still keeps a local copy of the objects it
  runs, in its data directory, as without a bucket. Use disk encryption
  there. Once the workload's lease has moved to another host, the old
  host deletes its copy within minutes (it is only a cache; the bucket is
  not touched). `tw undeploy --purge-storage` deletes every host's copy
  and the workload's data in the bucket
  ([#834](https://github.com/rosskukulinski/tailworks/issues/834)).

## How the bucket is kept safe

- **The credentials stay in the host agent.** A workload's workerd reaches
  the bucket only through a proxy on loopback, owned by tw-hostd. workerd
  signs its requests with credentials that open only that proxy. The proxy
  checks them, then signs again with the bucket's own.
- **Each workload reaches only its own prefix.** The proxy refuses any
  other key, prefix or bucket, so one tenant's workload can't read another
  tenant's objects even though they share a bucket. It forwards only the
  S3 calls workerd's cluster mode makes (reads, writes, deletes and
  listings of the workload's own keys), so server-side copies, ACLs,
  policies and multipart uploads are refused.
- **The sandbox stays narrow.** Under Seatbelt or Landlock, workerd may
  connect to one more loopback port (the proxy) and listen on one (its
  cluster address, loopback only). It never gets a route to the bucket's
  own address.
- **Fencing.** mgmt's lease decides which host runs a workload
  ([ADR-028](design/adr/028-database-lease-clock-hosts-fence-themselves.md)).
  The bucket decides which process may acknowledge a write to each object.
  When a host fences itself, or a workload is undeployed or redeployed, its
  workerd gets SIGTERM and hands every object back to the bucket, so the
  next host serves them at once. hostd then closes that workerd's proxy, so
  nothing it still had in flight reaches the bucket.
- **A workerd can't outlive its host agent's hold.** If tw-hostd dies
  (SIGKILL, an OOM kill, a crash) and leaves a workload's workerd running,
  that workerd loses the bucket with it: the proxy was inside tw-hostd, and
  a restarted tw-hostd's proxies don't take the old credentials. The
  orphan can't renew its lease in the bucket, so it leaves the cluster by
  itself (about 11 seconds later, measured) and can't keep its objects
  from the next host. The stock workerd exits then; the patched one stops
  its Durable Objects and stays up, unreachable without tw-hostd. A
  restarted tw-hostd kills any workerd a previous run left behind before
  it starts new ones.

## Bucket outages and crashes

A replicated workload runs on the patched workerd that tailworks releases
ship as `bin/workerd-cluster`, next to the stock `bin/workerd`
([ADR-patched-workerd](design/adr/patched-workerd.md)). It is the pinned
workerd with two opt-in cluster-mode changes
([design/upstream/](design/upstream/README.md)). Every other workload
runs the stock workerd.

- **A bucket outage stops only the Durable Objects.** About 11 seconds
  into a full bucket stall, workerd can no longer keep its lease, so it
  leaves the cluster: it stops every Durable Object it runs, fails their
  requests in flight, and fails each later request for one at once. Its
  stateless Worker keeps serving
  ([#696](https://github.com/rosskukulinski/tailworks/issues/696)).
  hostd reports `bucket_unreachable`, and once the bucket answers it
  restarts workerd, which rejoins the cluster. Other hosts take the
  objects over once the lease expires, as after a crash.
- **A crashed workerd's objects answer at once.** Each instance of a
  workload keeps one cluster node id across its restarts
  (`cluster-node-id`, next to the workload's DO storage). hostd starts the
  restarted workerd only after the crashed one is gone, so the new process
  takes the old one's place in the bucket instead of waiting out its
  lease ([#697](https://github.com/rosskukulinski/tailworks/issues/697)).
  A blue/green deploy's new instance gets a new id, since both instances
  run for a moment.

hostd checks the binary for the two changes before it uses them, and
logs which workerd replicated workloads run. A host without the patched
binary, such as a build from source that uses the npm workerd, runs them
on the stock workerd: a bucket outage then stops the whole workload,
stateless Worker included, until the bucket answers, and a crashed
workerd's objects wait about 20 seconds for its lease to run out. A
Python Worker also keeps the stock workerd, because its Pyodide snapshots
are made by it.

## Moves and automatic failover

Without a bucket, mgmt guards every move of a workload with Durable
Objects, because its storage stays on the old host's disk
([ADR-028](design/adr/028-database-lease-clock-hosts-fence-themselves.md)
§3): a takeover from a silent host needs `--force-takeover`, a
`--replace` off a live host needs it too, and `tw host drain` needs
`--allow-local-state-loss`.

A workload whose deployment last reported `replicated` (or
`bucket_unreachable`: its acknowledged writes are in the bucket all the
same) moves without any of those:

- **To a host on the same bucket only.** Each host with `-do-bucket`
  advertises a fingerprint of its bucket, prefix and endpoint (the
  `do-bucket:…` feature in `tw host ls --json`). Placement sends a
  replicated workload only to a host with the same one. If there is none,
  the deploy fails with `no_host` and says so. `--force-takeover` lifts
  the requirement, and the objects start empty on a host without the
  bucket.
- **`tw deploy --replace`** and **`tw host drain`** move it with its
  objects. The old workerd hands them back to the bucket as it stops.
- **`tw host rm --force`** moves it too, the way `tw host drain` does,
  before it kills the host's other workloads. If it can't move (no other
  live host on the bucket, or a silent host's lease hasn't expired yet),
  nothing is removed: the command fails with
  [`host_workloads_unmoved`](errors.md#host_workloads_unmoved) and the
  host stays cordoned. Add a host on the bucket and retry, or undeploy the
  workload; its objects stay in the bucket.
- **Automatic failover.** When a host stops heartbeating, mgmt waits for
  the workload's lease to expire (45 s after the host's last renewal, so
  the host has fenced itself 30 s in), then redeploys the workload on
  another host with the bucket. Nobody has to run anything. The deploy is
  audited with `by: tw-failover`, `takeoverFrom` and `doReplicated`. A
  workload that can't move (no host with the bucket) is tried again every
  minute.

  Measured with `make e2e-do-cluster` (`TestAutoFailover`, local RustFS):
  with the host cut off from mgmt, mgmt moved the workload 46.7 s after the
  cut, and the object answered on the new host 0.09 s after it started,
  with all 236 acknowledged writes. After `kill -9` of the host agent and
  its workerd: 46.8 s and 0.33 s, with every acknowledged write. After
  `kill -9` of the host agent alone, its orphaned workerd stopped 10.6 s
  later; mgmt moved the workload at 46.5 s and the object answered 0.11 s
  after it started, with every acknowledged write. A host without the
  bucket was never chosen.

Workloads that aren't replicated (`local`, no report yet, or no bucket)
keep the guarded path. Two more things are decided, not gaps
([ADR-056](design/adr/056-do-replication.md#decisions-on-moves-and-failover-542)):

- **Stateless workloads aren't failed over automatically.** Moving one
  during a partition would run two copies under one identity. Run
  replicas of a stateless workload for availability.
- **Replica groups aren't failed over automatically either.** They rely on
  their own replicas. `tw deploy --replace` and `tw host drain` still move
  a group.

## Known limits

This first version is opt-in and experimental. Know these before you turn
it on:

- **`tw kv key …` and `tw d1 …` on a handed-over store need the workload
  running**: they go to its Store object on the workload's host, since
  mgmt's journal is retired. The journal size `tw d1 ls` and
  `tw kv namespace ls` show stops at the hand-over.

- **Every write waits for the bucket.** A write is acknowledged after one
  upload and one read of the object's ownership record. Expect about 10 ms
  per write against a bucket on the same network, and more for a distant
  one. A macOS host adds about 6 ms per write, because workerd flushes the
  drive's cache at each commit
  ([#695](https://github.com/rosskukulinski/tailworks/issues/695)). A failing bucket makes a write wait about 4 seconds of retries
  before it fails.
- **Existing objects aren't imported.** A workload whose Durable Objects
  were written before the bucket was configured stays on local disk, with
  state `local`. To replicate it, deploy it under a new name, or remove its
  DO storage (`<data-dir>/tenants/<tenant>/workloads/<workload>/do`) after a
  `tw backup`, accepting that its objects start empty. This is by design:
  an importer would have to write workerd's experimental bucket format.
- **Turning the bucket off** keeps each host's local copy, which may lack
  objects that last ran on other hosts. Writes made without the bucket
  don't reach it, and turning it on again later replaces them with the
  bucket's copy. Handed-over KV, D1 and R2 stores refuse service without
  the bucket until you rebuild their journals first: run
  `tw store rejournal <kind> <name>` for each while the workload still
  runs with the bucket ([below](#turning-the-bucket-off-for-stores)).
- **The process tier only.** The microVM tier keeps Durable Objects on its
  encrypted volume (state `local`).
- **`tw backup`** copies this host's local copy of each object, which can
  be behind the bucket. Back up the bucket itself.
- **Deploys stop the old workerd for up to about 3 seconds** while it hands
  its objects off. Requests wait for it, then go to the new deployment.
- **Every host's clock must agree** within about 2 seconds with the
  bucket's.
- **A failed-over host that resumes from a stall** (a long SIGSTOP or VM
  pause) is fenced as any stateful workload is: until a heartbeat sent
  after the stall succeeds, its replicated workloads refuse requests and
  outbound calls, and that heartbeat's revoke stops them
  ([#501](https://github.com/rosskukulinski/tailworks/issues/501),
  [locks.md](locks.md)). The bucket refuses its writes to Durable Objects
  either way. What no fence can do is recall a request that left before
  the stall; use [fencing tokens](locks.md#fencing-tokens) for that.
