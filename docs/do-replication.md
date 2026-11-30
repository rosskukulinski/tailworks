# Replicated Durable Object storage (experimental)

By default a workload's Durable Objects live on the disk of the host that
runs it. If that machine is lost, so are they (back them up with
`tw backup`). When a workload moves to another host, its objects start
empty there.

With a bucket, tailworks replicates them instead. Every commit of a Durable
Object (classes, D1 and KV, Workflows) is in the bucket before its result
is released to the caller. An object restores from the bucket wherever it
runs next: after a crash, a fence, or a move to another host. This uses
workerd's experimental cluster mode. The design is
[ADR-056](design/adr/056-do-replication.md).

It is off unless you turn it on. Without a bucket nothing changes.

## Bring your own bucket

tailworks doesn't ship, bundle or run S3-compatible storage. You point it
at a bucket you run or rent:

- Cloudflare R2 or AWS S3, or
- a self-hosted S3-compatible server that supports conditional writes
  (`If-None-Match: *` and `If-Match`). workerd checks this each time it
  starts and refuses a server that ignores them.

Give the bucket a lifecycle rule that aborts incomplete multipart uploads.
The bytes in it aren't encrypted by tailworks. Rely on the bucket's
server-side encryption, as for R2 blobs on an `s3` backend
([r2.md](r2.md)).

Each workload uses its own prefix, `<prefix>/<tenant>/<workload>/`. Every
host that may run the workload must use the same bucket and prefix.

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
| `bucket_unreachable` | The bucket stopped answering, so the workload's workerd stopped. It restarts once the bucket answers. |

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

## Known limits

This first version is opt-in and experimental. Know these before you turn
it on:

- **A bucket outage stops the whole workload, including its stateless
  Worker.** workerd stops serving about 11 seconds into a full bucket stall
  (that is how it keeps two hosts from acknowledging writes to one object),
  and the stateless Worker runs in the same process. hostd reports
  `bucket_unreachable` and restarts workerd as soon as the bucket answers.
  After an outage shorter than about 20 seconds, objects also wait out the
  rest of the stopped process's lease, as after a crash (below).
  Without a bucket, a stateless Worker keeps serving through outages
  ([#696](https://github.com/rosskukulinski/tailworks/issues/696)).
- **After a workerd crash, its objects wait about 20 seconds.** hostd
  restarts a crashed workerd at once and its stateless routes answer, but
  the new process can't reclaim the old one's objects until the old
  process's lease in the bucket runs out. workerd has no stable process
  identity to reclaim them with
  ([#697](https://github.com/rosskukulinski/tailworks/issues/697)). A clean
  stop (deploys, undeploys, fences) has no such wait.
- **Every write waits for the bucket.** A write is acknowledged after one
  upload and one read of the object's ownership record. Expect about 10 ms
  per write against a bucket on the same network, and more for a distant
  one. A failing bucket makes a write wait about 4 seconds of retries
  before it fails.
- **Existing objects aren't imported.** A workload whose Durable Objects
  were written before the bucket was configured stays on local disk, with
  state `local`. To replicate it, deploy it under a new name, or remove its
  DO storage (`<data-dir>/tenants/<tenant>/workloads/<workload>/do`) after a
  `tw backup`, accepting that its objects start empty.
- **Turning the bucket off** keeps each host's local copy, which may lack
  objects that last ran on other hosts. Writes made without the bucket
  don't reach it, and turning it on again later replaces them with the
  bucket's copy.
- **The process tier only.** The microVM tier keeps Durable Objects on its
  encrypted volume (state `local`).
- **`tw backup`** copies this host's local copy of each object, which can
  be behind the bucket. Back up the bucket itself.
- **Deploys stop the old workerd for up to about 3 seconds** while it hands
  its objects off. Requests wait for it, then go to the new deployment.
- **Every host's clock must agree** within about 2 seconds with the
  bucket's.
