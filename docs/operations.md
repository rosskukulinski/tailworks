# Operations runbook

What an operator sees when tailworks is unwell, one section per symptom:
what it means, how to confirm it, what to do, and the rule the behaviour
follows. Each section links the page that owns its area rather than
repeating it. The problems a developer hits first (`tw up` fails, a first
deploy that doesn't answer, `tw link`, `tw doctor` on a laptop) are in
[troubleshooting.md](troubleshooting.md); every error code is in
[errors.md](errors.md), and `tw docs show errors.md#<code>` prints one
offline.

## Where the signals are

| You want | Where it is |
|---|---|
| This machine's health | `tw status`: the supervisor, mgmt, the host (heartbeat age), each workload's status, degraded stores. `tw status --json` has them as `healthy`, `supervisor`, `mgmt`, `host`, `hostStatus`, `workloads`, `degradedStores` ([cli-json.md](cli-json.md)). It fails with [`unhealthy`](errors.md#unhealthy) when mgmt doesn't answer or no host is live |
| Every host | `tw host ls`: STATUS (`live`, `stale` or `pending`), SEEN (the last heartbeat), LEASES (`<namespace>@<epoch>`). `--json` adds `skew` (why placement skips the host) and `cordonedAt` |
| Every deployment | `tw ls`: status, an `error:` line, the placement reason; `tw deployments <workload>` for one workload's history |
| mgmt's own view | `GET /v1/status` on mgmt ([the operator API](contracts/mgmt-api.md#operator-api)): `ok`, `clock`, `replicas`, `versions` (with `skewed`), `pendingDeviceDeletes` |
| The daemons' logs | `tw logs --component mgmt|hostd|supervisor` on the machine that runs them (`~/.tailworks/logs/`, [footprint.md](footprint.md#files)) |
| Who did what, and whether the trail verifies | `tw audit`; `tw audit --all` verifies every chain |
| A store that stopped applying its journal | `tw status`; `tw d1 ls`, `tw kv namespace ls`, `tw r2 bucket ls` (`degraded`) |
| This machine's prerequisites, disk and quotas | `tw doctor` |

## The timings behind the symptoms

Every host heartbeats to mgmt once a second (`hostd.DefaultHeartbeat`,
`hostd/timing_defaults.go`). Three deadlines follow from heartbeats that
stop succeeding. They are the decision of
[ADR-028](design/adr/028-database-lease-clock-hosts-fence-themselves.md),
and `TestFenceBelowLease` (`hostd/fence_test.go`) keeps them in order.

| Since the last successful heartbeat | What happens | Constant |
|---|---|---|
| 10 s | mgmt stops placing new work on the host: `stale` in `tw host ls`, and [`no_host`](errors.md#no_host) if it was the only candidate. What the host runs is not touched | `HostLeaseTTL`, `mgmt/types.go` |
| 30 s | the host refuses requests to its workloads with Durable Objects ([`503 upstream_unavailable`](errors.md#upstream_unavailable)) and, at its next failed heartbeat, stops them (`heartbeat lost`). Stateless Workers and `"fence": "never"` classes keep serving | `DefaultFenceAfter`, `hostd/host.go` |
| 45 s | the workload's namespace lease expires, so another host may take it: a deploy pinned elsewhere, `--force-takeover`, `tw host rm --force`, or the automatic failover of a workload whose Durable Objects are replicated to a bucket | `NamespaceLeaseTTL`, `mgmt/types.go` |

The fence window is fixed: a host refuses to start with more than 40 s
(`MaxFenceAfter`, `hostd/host.go`), which keeps 5 s under the lease for
heartbeat latency and clock-rate drift. The host measures it on its own
monotonic clock, from the moment the last successful heartbeat *left*;
mgmt measures the lease on the database's clock, never on a replica's
wall clock. Measured end to end with the default timings
([locks.md](locks.md)): the cut-off host answered its last request 32.8 s
after it lost mgmt, and the takeover was accepted at 45.3 s.

## `tw status` says mgmt is down, or exits `unhealthy`

`tw status` marks mgmt `✗` when this machine's mgmt doesn't answer
`GET /v1/status`; `healthy` is then false and the command fails with
[`unhealthy`](errors.md#unhealthy). A linked machine gets
[`mgmt_unreachable`](errors.md#mgmt_unreachable) instead.

**What it means.** mgmt is the control plane only. While it is down
([ADR-028 §3](design/adr/028-database-lease-clock-hosts-fence-themselves.md)):

- Stateless workloads keep serving on every host. Their KV, D1 and R2
  stores answer reads from the host's copy and refuse writes with
  [`store_unavailable`](errors.md#store_unavailable).
- Nothing new happens: no deploys, kills or new nodes, and every `tw`
  command that talks to mgmt fails.
- Workloads with Durable Objects are stopped by their hosts once 30 s
  pass without a heartbeat, and come back by themselves when mgmt does
  ([below](#a-host-fenced-its-stateful-workloads-heartbeat-lost)). On a
  `tw up` machine the embedded host does the same.

**Confirm.** `tw logs --component mgmt` says why it stopped and
`tw logs --component supervisor` what the supervisor did: it exits with
[`mgmt_failed`](errors.md#mgmt_failed) when mgmt won't stay up, and under
`tw up --service` systemd or launchd starts it again within seconds
([troubleshooting.md](troubleshooting.md#tw-up-fails)). mgmt answering
with `ok: false` is a different case: the clock or the replica registry
([below](#get-v1status-says-clockok-false-or-mgmt-logs-clock-skew)).

**Fix.** Whatever the log names; without a service, `tw up`. If mgmt is
up but its database isn't, see
[Writes fail with `store_unavailable`](#writes-fail-with-store_unavailable).
To keep mgmt answering through one machine's outage, run replicas
([postgres.md](postgres.md#several-mgmt-replicas-ha)).

## A host is `stale` in `tw host ls`

`tw host ls` shows STATUS `stale` and a SEEN of more than 10 s ago
(`/v1/hosts/{id}`: `status`, `lastSeen`).

**What it means.** No heartbeat within 10 s (`HostLeaseTTL`): placement
treats the host as dead and skips it. Nothing it runs has been touched,
and it still holds its leases. A deploy of one of its workloads pinned to
another host (`tw deploy --host h2`) is refused with
[`lease_held`](errors.md#lease_held) until the lease expires at 45 s, and
a stateful one with [`takeover_unconfirmed`](errors.md#takeover_unconfirmed)
after that. The host is either down, or up and cut off from mgmt; in the
second case it fences its stateful workloads at 30 s and keeps serving
the stateless ones.

**Confirm which.** On the host machine, `tw status` (is the supervisor
up, how old is the heartbeat) and `tw logs --component hostd`: the
`heartbeat failed` lines carry the error. A connection error is the
network or the policy (the host's `tag:tw-host` needs a grant to
`tag:tw-mgmt`, or to `svc:tw-mgmt` with replicas,
[services.md](services.md#mgmt-replicas-svctw-mgmt)); every host failing
at once is mgmt or its database
([above](#tw-status-says-mgmt-is-down-or-exits-unhealthy)).

**Fix.** Bring the host, or its path to mgmt, back: its next successful
heartbeat renews its leases, and the workloads it fenced redeploy on
their own. If it is gone for good, `tw host rm <id> --force` kills its
objects and releases its leases
([`host_holds_leases`](errors.md#host_holds_leases)). Durable Object
storage that was only on its disk is lost with it; storage replicated to
a bucket moves with the workload to another host on that bucket, by
`tw host rm --force` or by itself once the lease expires
([do-replication.md](do-replication.md#moves-and-automatic-failover)).
Don't force a host that is only cut off: it fences itself at 30 s, and
until then `tw host rm --force` or `--force-takeover` could run two
copies of its objects.

## A host fenced its stateful workloads (`heartbeat lost`)

On the host, hostd logs
`no successful heartbeat; self-fencing stateful workloads (stateless keep serving)`
with `after=30s`, and `tw status` shows each affected workload as
`stopped` with `heartbeat lost` (`tw status --json`: `workloads[].Status`,
`.Error`). Callers get
[`503 upstream_unavailable`](errors.md#upstream_unavailable) whose message
begins "this host has had no successful heartbeat to mgmt for …", from
the moment the last successful heartbeat is 30 s old, before the stop.
`tw ls`, which asks mgmt, may still show the deployment `active` on that
host: the host can't report while it is cut off.

**What it means.** The host lost mgmt for 30 s (`DefaultFenceAfter`), so
it stopped every workload whose assignment says `fence`: any Durable
Object class not marked `"fence": "never"`, and Workflows, whose
instances live in DO storage. It did so before its leases could pass to
another host. Nothing is lost: the objects' storage stays on the host's
disk (or in the bucket), and stateless workloads keep serving. The rule:
a host stops serving stateful workloads before its namespace lease can be
taken over, `FenceAfter` (30 s) + margin < `NamespaceLeaseTTL` (45 s)
(ADR-028 §3–4).

**Confirm the cause.** The `heartbeat failed` lines before it say why:
mgmt down ([above](#tw-status-says-mgmt-is-down-or-exits-unhealthy)),
the database down for every replica
([postgres.md](postgres.md#what-the-fence-assumes-of-the-database)), or
the host's own path to mgmt. A host that was *stalled* (a paused VM, a
frozen process) logs no failure at all, but refuses requests the same way
until a heartbeat sent after the stall succeeds ([locks.md](locks.md),
the stall fence).

**Fix.** Restore the heartbeat; nothing else is needed. At the first
successful heartbeat the host re-reads its assignments and redeploys the
stopped workloads (hostd logs `deployment active` for each), about a
minute until their objects rejoin
([upgrading.md](upgrading.md#hosts-by-hand)). If a 30 s pause costs more
than a possible second copy, mark the class `"fence": "never"` in
`tailworks.jsonc`
([hosts.md](hosts.md#where-a-workload-runs-placement-multi-host)): it
keeps serving through the outage and is never guarded on a move.
Replicating DO storage to a bucket doesn't avoid the fence, but lets mgmt
move the workload to a live host once the lease expires
([do-replication.md](do-replication.md#moves-and-automatic-failover)).

## `tw deploy` is refused: `lease_held`, `move_unconfirmed`, `takeover_unconfirmed`

All three say a namespace lease stands between the deploy and the host it
chose. A lease has one holder, moves only by one conditional write at a
new epoch, and can be taken over only after it expires (ADR-028 §1;
mgmt's `AcquireLease` and `MoveLease`).

- [`lease_held`](errors.md#lease_held), "runs on host h1 (live, epoch N,
  last seen …); it can't be placed elsewhere while h1 holds it": the
  deploy pinned another host (`--host`) while the holder is healthy.
  Redeploy with `--replace` to move it, `tw host drain h1` to move
  everything off that host, or `tw host rm h1 --force` if it is gone.
- `lease_held`, "is still leased to host h1 … this mgmt last saw it … (a
  host is dead to placement after 10s), and the lease expires in …": the
  holder stopped heartbeating but its lease hasn't run out. `Retry-After`
  is the time left; deploy again after it, or pin a live host. A stateful
  workload then meets `takeover_unconfirmed`, below.
- `lease_held`, "runs on host h1, which can no longer take it (…)": the
  holder is live but no longer eligible; the message says why. Redeploy
  with `--replace`.
- [`move_unconfirmed`](errors.md#move_unconfirmed): `--replace` would move
  a stateful workload off a live host and leave its Durable Object
  storage behind. `--replace --force-takeover` accepts the empty start;
  `--host` with the current host keeps it there.
- [`takeover_unconfirmed`](errors.md#takeover_unconfirmed): the holder is
  silent but still registered, so it may still serve the objects from its
  own disk. `tw host rm <id> --force` if it is gone, `--force-takeover`
  to move anyway (audited), or wait for it to come back.
- [`lease_changed`](errors.md#lease_changed): the lease moved under a
  `--replace` (another deploy, a drain, a failover). Deploy again.

With DO storage replicated to a bucket, moves need no confirmation and
failover is automatic
([do-replication.md](do-replication.md#moves-and-automatic-failover)).
`tw ls` shows each deployment's placement reason
([hosts.md](hosts.md#where-a-workload-runs-placement-multi-host)).

## A deployment is `crashloop` or `failed`

`tw ls` shows `crashloop` with how many times the workload exited and
workerd's last lines, or `failed` with an `error:` line; `tw deploy` ends
with [`deploy_crashloop`](errors.md#deploy_crashloop) or
[`deploy_failed`](errors.md#deploy_failed). `crashloop` is a workload
that served once and keeps exiting: hostd restarts it with a backoff from
200 ms to 5 min and never gives up, it keeps its lease and its nodes,
callers get `503 upstream_unavailable` until a restart answers, and it is
`active` again on its own. `failed` is a workload that never served:
three quick restarts, then hostd stops trying; fix it and deploy again.
Both are the workload's problem, not the platform's: `tw logs <workload>`
and `tw logs <workload> --console`. Details:
[observability.md](observability.md#crash-loops),
[troubleshooting.md](troubleshooting.md#the-deployment-is-failed-in-tw-ls).

## A store is degraded (`✗ store …`, `store_degraded`)

`tw status` prints `✗ store <kind> <name> of workload <w> (tenant …) ·
journal entry N failed to apply …` with a `fix:` line; `tw d1 ls`,
`tw kv namespace ls` and `tw r2 bucket ls` show `degraded` under the
store; the Worker's writes fail with
[`store_degraded`](errors.md#store_degraded); the audit trail has
`store_replay_failed`.

**What it means.** The store's object on the workload's host couldn't
apply one journal entry and stopped there rather than skip it: reads
answer from what applied before, writes are refused, and every later sync
tries the entry again. Only non-deterministic SQL on replay, an entry
written by a newer tailworks, or a corrupt entry does this. The rule:
journal appends are ordered, and an entry that can't be applied degrades
the store instead of letting hosts diverge
([ADR-044](design/adr/044-platform-stores.md)).

**Fix.** [d1.md, Recovery](d1.md#recovery). An entry from a newer
tailworks needs a tw-hostd upgrade. Otherwise `tw d1 export` what
applied, then either `tw d1 repair <db> --skip <seq> --yes` (audited as
`store_repair`; [`store_not_degraded`](errors.md#store_not_degraded) if
the entry isn't the one the host reported) or rebuild the database from
the export. KV namespaces and R2 buckets degrade the same way, and only
for the newer-tailworks or corrupt-entry reasons.

## Writes fail with `store_unavailable`

Workers get [`store_unavailable`](errors.md#store_unavailable) on KV, D1,
R2 and queue writes; `tw` commands and the API get a `503` with
`Retry-After`. The host couldn't reach mgmt's journal within 10 s, or
mgmt couldn't reach its database. Reads still answer from the host's copy
(after waiting up to 2 s for mgmt) if the store had caught up on this host
before.

**Confirm.** `tw status` for mgmt and the host. On a replica,
`GET /v1/status` shows `clock.ok: false` with the message "store clock
last sampled … ago (limit 30s): is the store reachable?" once the
database hasn't answered for 30 s (`MaxClockSyncAge`, `mgmt/storeclock.go`;
the clock is sampled every 5 s), and mgmt logs `clock skew` with the same
text. With replicas, one whose checks fail three times in a row (every
2 s) withdraws itself from `svc:tw-mgmt`, so hosts' connections move to
another ([services.md](services.md#mgmt-replicas-svctw-mgmt)).

**Fix.** The database, or the network to it. If every replica loses the
database, hosts fence their stateful workloads after 30 s:
[postgres.md](postgres.md#what-the-fence-assumes-of-the-database).

## `GET /v1/status` says `clock.ok: false`, or mgmt logs `clock skew`

Only with Postgres (`clock.source: postgres`); with SQLite the source is
`local` and always ok. mgmt samples the database's clock every 5 s and
runs every lease, liveness and expiry decision on it, never on a
replica's wall clock (ADR-028 §1). The warning has two forms:

- "this replica's wall clock is … from the store clock (limit 2s): fix
  NTP on this machine" (`MaxClockOffset`, `mgmt/storeclock.go`).
  Ownership decisions are unaffected; what still runs on the wall clock
  is informational timestamps and throttles. Fix NTP; mgmt logs
  `clock ok` when it is back.
- "store clock last sampled … ago (limit 30s): is the store reachable?"
  (`MaxClockSyncAge`): the database isn't answering, see
  [above](#writes-fail-with-store_unavailable).

The top-level `ok` of `GET /v1/status` is false while either holds. It
warns rather than refusing traffic: after ADR-028 §1, wall-clock skew
can't displace a lease holder (the multi-replica loop tests this at
0–20 s of skew, `TestMM_H10_LeaseClockSkew`).

## A mgmt replica refuses to start

`tw-mgmt` exits with `refusing to start: …` (`tw logs --component mgmt`,
or its own output). It checks the replica registry before it loads any
shared secret, so the message names the conflict instead of a secret it
can't read:

- "another tw-mgmt replica (…, seen … ago) shares this store, but this
  replica keeps auth keys in file custody on this machine only": run
  every replica with `-custody setec -setec-url <same URL>`, or run one
  replica ([postgres.md](postgres.md#several-mgmt-replicas-ha); moving
  an install off file custody:
  [postgres.md](postgres.md#move-file-custody-to-setec)).
- "replica … shares this store with file custody on another machine; its
  keys are unreadable here": the other replica needs setec custody too.
- "replica … uses custody …, this replica …; replicas sharing a store
  must share custody": point both at the same setec.
- "replica …: tw-mgmt X and tw-mgmt Y: replicas more than one release
  line apart may not run together; finish the previous upgrade first":
  roll the older replicas forward first
  ([upgrading.md](upgrading.md#what-may-run-together)).
- "version_skew: this store was migrated by tw-mgmt X or newer (a
  contract migration), and this tw-mgmt is Y": run that version or
  newer, or restore the pre-upgrade backup
  ([upgrading.md](upgrading.md#stores-and-data-formats)).

A conflict that appears after start (a replica started on an older
version, a registry row edited) doesn't stop a running replica: it is
logged as `replica conflict`, and `GET /v1/status` shows
`replicas.ok: false` with the message. `replicas.live` counts the
replicas seen in the last 30 s (`ReplicaLiveTTL`, `mgmt/replicas.go`). A
replica that crashed keeps its ID (`replica.id` in its state dir), so
restarting it is not a second replica, and one that is gone drops out of
the count after 30 s. The rule: replicas sharing a store share custody,
and replicas more than one line apart never run together
([ADR-041 §7](design/adr/041-upgrades-and-releases.md)).

## A host is refused with `version_skew`, or placement skips it

[`version_skew`](errors.md#version_skew) at registration, audited as a
`deny`: the host is newer than mgmt (hosts upgrade after mgmt). A host
more than one release line behind mgmt registers and heartbeats, keeps
what it runs, but placement skips it: `GET /v1/status` lists it under
`versions.skewed`, `tw host ls --json` says why in `skew`, and a deploy
that needs a feature only newer hosts offer fails with
[`feature_unavailable`](errors.md#feature_unavailable), naming them.
**Fix:** upgrade in order, mgmt then hosts
([upgrading.md](upgrading.md#what-may-run-together)); a fleet upgrade run
does it in that order.

## `tw audit` says `chain NOT VERIFIED`

`tw audit` ends with `chain NOT VERIFIED: N records · <chain> BROKEN at
<seq> (<error>)` and fails with
[`audit_unverified`](errors.md#audit_unverified): a record's hash, its
link to the previous record, or a host's signature doesn't verify.

Two things look like this and aren't: a host that restarts continues its
chain from the head mgmt holds (hostd logs `audit chain continued from
mgmt's head`) or, when it couldn't save the head, starts a new segment
(`audit: saving the chain head failed; the next start begins a new chain
segment`); and retention pruning, which `tw audit` reports as "from N:
retention pruned the older records" on a chain that still verifies.

A broken chain is tampering or a store problem. Treat the trail as
suspect, keep `tw audit --json` (every record, for the investigation),
`tw logs --component mgmt`, and report it ([SECURITY.md](../SECURITY.md)).
The rule: the chain never loses a record silently; truncation and
tampering are detectable
([security-model.md](security-model.md#what-tw-audit-shows)).

## A fleet upgrade run paused or won't start

`tw upgrade fleet` stops following with
[`upgrade_paused`](errors.md#upgrade_paused) when a gate fails (a host
that didn't come back within `--settle`, a canary that failed its soak) or
someone paused it: `tw upgrade fleet status` shows the step and the
reason; fix it, then `tw upgrade fleet resume`, or
`tw upgrade fleet abort` (which uncordons the host in progress).
[`upgrade_blocked`](errors.md#upgrade_blocked): `tw upgrade fleet --plan`
lists each blocker with its fix. On a `tw up` machine, an upgrade that
rolled itself back says so with
[`upgrade_failed`](errors.md#upgrade_failed), and
`tw logs --component mgmt` has why the new release wasn't healthy
(`tw logs --component hostd` on a host joined with `tw up --join`). The
run's steps and gates: [upgrading.md](upgrading.md#a-fleet-tw-mgmt-replicas-and-remote-hosts).

## `tw doctor` warns about disk, stores, the DO bucket or workerd's age

The operator checks, beyond the ones in
[troubleshooting.md](troubleshooting.md#tw-doctor-warns):

- `data_disk`: warns under 5 GiB or 10 % free on the volume holding the
  state dir, fails under 1 GiB ("mgmt and the host will start failing
  writes"). Free space, or move the state dir (`tw down`, move it,
  `tw up --state-dir`); `tw tenant ls` shows what each tenant stores.
- `store_sizes`: a store, queue or tenant quota is over 80 % full. Delete
  data, consume or purge queues (`tw queues purge`), or raise the quota
  (`tw tenant set <tenant> --max-store-bytes 20GiB`, `--max-queue-bytes`,
  `--max-stores`); [limits.md](limits.md#tenant-storage).
- `do_bucket`: the DO bucket fails its check. `warn` means it is
  unreachable, and replicated workloads stop until it answers
  (`bucket_unreachable` in `tw status`); `fail` means it misbehaves
  ([do-replication.md](do-replication.md#which-buckets-work)).
- `workerd_age`: the pinned workerd is more than 30 days old; V8 fixes
  reach the host only through a new tailworks release:
  `tw version --check`.
- `custody_key`: the file custody key is more than 365 days old (its age
  is the time since `custody.key` was written: the install, or the last
  rotation). Rotate it: `tw down`, `tw custody rotate`, `tw up`
  ([secrets.md](secrets.md#rotating-the-custody-key)). The check fails
  when a rotation was left unfinished (`custody.key.new` beside the key;
  tw-mgmt refuses to start): the same command finishes it. On setec
  custody it is an `info` row: setec manages its own key.

## The store was restored, or the database went back in time

After any restore of mgmt's store, run the restore fence: every lease
epoch jumps past every epoch handed out since the backup, so no fencing
token is issued twice ([locks.md](locks.md)). `tw restore` and
`tw upgrade rollback --restore` do it for SQLite
([INSTALL.md](INSTALL.md#restore-tw-restore)); after `pg_restore`, or
your provider's point-in-time recovery, run
`tw-mgmt restore-fence -db-file <dsn file>` before `tw up`
([postgres.md](postgres.md#back-up-and-restore-with-postgres)). Store
objects on hosts whose copy is ahead of the restored journal start over
from it on their next sync. The rule: lease epochs are monotonic
(ADR-028 §1).
