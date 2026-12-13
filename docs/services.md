# Tailscale Services

tailworks uses [Tailscale Services](https://tailscale.com/kb/1552/tailscale-services)
in two places:

- **workloads:** a workload's entry node (its default export) can host a
  Service. Callers then use a stable name and VIP that don't change when the
  workload node is re-minted, redeployed or moved to another host;
- **mgmt replicas:** several `tw-mgmt` replicas on one Postgres can host one
  Service (e.g. `svc:tw-mgmt`), so hosts reach whichever replica is healthy
  (measured with two replicas: when the serving one fails or stops, the
  other answers within about 8 s; see [Measured](#measured-tailnet-1-production-control-2026-11-13)).

Durable Object instances never host Services. A DO is single-instance, and
its node *is* its identity: per-object egress attribution, `tw kill`, and
spawn lineage all hang off that node.

## How it works (`internal/tssvc`)

`tsnet.Server.ListenService` forwards Service traffic to a host loopback
socket. The backend then sees `127.0.0.1` as the caller, or has to trust a
PROXY header that any local process could forge. Tailworks authenticates every
request with WhoIs on the connection's source address, so it can't use that.
Instead, tailworks:

1. advertises the Service in the node's prefs (`AdvertiseServices`);
2. adds an **empty** TCP handler for the Service port to the serve config.
   Netstack then intercepts flows to the VIP, but serve has nothing to do
   with them (no `TCPForward`, no HTTP), so they fall through to tsnet's
   fallback TCP handlers;
3. registers a fallback handler that hands VIP flows (any destination that
   isn't the node's own address, on an advertised port) to an in-process
   listener.

The `net.Conn` keeps the caller's real tailnet address, so netd's attributed
ingress (WhoIs, `request.cf.tailscale.caller`, cap narrowing) works exactly
as it does on the node's own address. Kill RSTs Service flows like any
other flow.

**App capabilities follow the address the caller dialed.** netd and mgmt
resolve the caller with `tssvc.WhoIs`, which asks for the caps that apply to
the connection's local address (`WhoIsForIP`):

- on a flow to the Service VIP, the caller has the caps of grants whose
  `dst` is the `svc:` name (or covers the VIP), and *not* those of grants to
  the host node's tags or address;
- on a flow to the node's own address, it is the other way round.

Plain `WhoIs` would compute caps for the node's own address on every flow:
on a VIP flow it misses the `svc:` grant's caps and shows the node grant's
caps the caller didn't use (H22, measured below).

## Workloads

```jsonc
// tailworks.jsonc
{
  "name": "support",
  "tailnet": {
    "tags": ["tag:tw-wl-support"],   // required: Service hosts are tagged nodes
    "service": true                    // svc:support; or "svc:helpdesk" / "helpdesk"
  }
}
```

**What `tw deploy` does:**

- **Preflight** (dry run): checks that the policy's
  `autoApprovers.services` lets the workload tags host the Service. If it
  doesn't, control would never route the Service to the node, so the deploy
  is refused with the entry to add:
  ```jsonc
  "autoApprovers": { "services": { "svc:support": ["tag:tw-wl-support"] } }
  ```
  `tw policy --apply` (or `tw deploy --apply-policy`) writes this entry
  for you: only the workload's own `svc:` name, approved only for the tags
  the workload node is deployed with. On Headscale, or when those tags
  aren't defined, it stays a line for you to add.
- **Service definition:** mgmt creates it (port `tcp:80`, the attributed
  HTTP ingress, plus `tcp:443` with [`tailnet.https`](#https-on-the-service-name))
  with the comment `managed by tw: tenant=<id> workload=<name>`.
  - A redeploy adopts its own definition. It lists `tcp:443` exactly while
    `tailnet.https` is on; any other port you added stays.
  - A Service with any other comment is refused with `409 service_conflict`.
    One tenant or workload can never take over another's name on a shared
    tailnet. To hand an existing Service to a workload, set its comment to
    that exact string.
  - A name that would share its MagicDNS name with an existing device is
    also refused, because MagicDNS answers the device first. This check is
    best effort: it's skipped if the credential can't list devices.
- **Credential:** the OAuth client needs **Services › Write**; without it
  the deploy fails with `502 service_api_failed` and says so.
- **Output:** the deploy prints
  `✓ service svc:support · http://support.<tailnet>/` (`https://` with
  `tailnet.https`), and `GET /v1/deployments/{id}` has `endpoint.service`.

**Callers need a grant to the `svc:` name**, for example
`{"src": ["tag:agent"], "dst": ["svc:support"], "ip": ["tcp:80"]}`.
App capabilities go in that same grant
(`"app": {"example.com/cap/support": [{"role": "agent"}]}`): a call through
the Service sees exactly those in `caps()`. A grant to the workload's tags
(`"dst": ["tag:tw-wl-support"]`) applies only to calls to the workload
node's own name or address, so a caller that uses both needs its caps in
both grants.

**When the host advertises the Service (`hostd/service.go`).** Tailscale
doesn't health-check Service hosts, so each host gates its own
advertisement. It advertises only while all of these hold:

- the deployment is active;
- its instance (workerd, or the Node app) answers health probes, every 2 s
  with a 1.5 s timeout;
- the workload node is ready.

It withdraws the Service:

- on undeploy, and so on self-fencing and when mgmt moves the workload to
  another host;
- after 2 failed probes in a row (one good probe brings it back);
- on a redeploy without `tailnet.service`;
- with the node, on `tw kill` or a close.

Withdrawing removes the serve-config entry, so the node stops intercepting
the VIP at once. It also turns off keep-alives on Service connections: idle
ones close, and active ones answer `Connection: close`. Callers' pooled
connections therefore re-resolve instead of sticking to a host that no
longer serves. Requests already in flight finish; a kill RSTs them.
`tw-hostd`'s status shows `Service {name, advertised, healthy, reason, https}`
per workload.

### HTTPS on the Service name

With `"https": true` next to `"service"` ([`tailnet.https`](tailworks-jsonc.md#tailnethttps)),
the Service is also served on `https://support.<tailnet>.ts.net/`, port 443,
with a certificate for the Service's own name:

- **TLS is terminated by tailworks, not by Tailscale's serve.** tssvc
  intercepts the VIP's `:443` exactly as it does `:80` (an empty serve-config
  handler), and netd terminates TLS in process with the certificate the
  host's node gets from its LocalAPI for `support.<tailnet>.ts.net`. Serve's
  own HTTPS handler would proxy from loopback and lose the caller. So WhoIs
  still sees the real caller, with caps scoped to the VIP as above, and the
  Worker sees an `https://` `request.url` and `X-Forwarded-Proto: https`.
- **The certificate:** control lists the Service name among a node's
  certificate domains once the node hosts the Service, and the node requests
  the certificate from Let's Encrypt through Tailscale like its own. The
  first one took from 35 seconds to 4 minutes in our runs; the host starts
  the request when it advertises, so the first `https://` calls right after
  the first deploy can wait for it, or fail until it's issued. A client must send the name (SNI); a TLS call to the bare VIP
  fails the handshake.
- **Callers need a grant on `tcp:443` too**, for example
  `{"src": ["tag:agent"], "dst": ["svc:support"], "ip": ["tcp:80", "tcp:443"]}`.
  The grant `tw deploy` and `tw policy` print covers both ports, and the
  preflight warns about a caller whose grant to the Service covers `tcp:80`
  but not `tcp:443`.
- **Health and withdrawal** are those of `:80`: both ports are advertised
  together, and withdrawn together on undeploy, a move, a kill or failed
  probes. A redeploy that turns `https` off re-advertises the Service on
  `:80` alone (it stays up on `:80` meanwhile) and drops `tcp:443` from the
  definition.
- **No certificates on the tailnet:** the deploy fails with
  [`tailnet_https_unavailable`](errors.md#tailnet_https_unavailable) before
  it replaces the active deployment, as for the node's own `https://`.
  Headscale refuses both `tailnet.service` and `tailnet.https`.
- **Hosts:** it needs hosts that offer the `service-https` feature
  ([upgrading.md](upgrading.md)); an older host isn't picked for such a
  workload.
- **Replicas:** each replica's workload node requests the Service
  certificate on its own (its own key, its own ACME order) and renews it on
  its own, so a renewal or a failed issuance on one host doesn't touch the
  others. A node keeps its certificate across redeploys; a new replica or a
  re-minted node issues a new one. Let's Encrypt allows only a few identical
  certificates for the same name per week (5 at the time of writing), so
  adding many replicas or re-minting nodes repeatedly in a week can leave a
  new host without a certificate for a while; hosts that have one keep
  serving.

**The definition outlives the deployment.** `tw undeploy` and `tw down`
withdraw the advertisement but keep the definition, so the VIP stays stable
for the next deploy. Delete it in the admin console (or via the API) when
the workload is gone for good.

**Egress to Services.** An object's `fetch("http://support.<tailnet>/")`
(or the bare `http://support/`, or the VIP itself) resolves from that
object's own netmap: the Service's MagicDNS record, routed by a peer that
has the VIP in its AllowedIPs. Host DNS is never used. If every host of
the Service is an object on the same host, netd delivers the call in
process to that object's Service ingress (RFC §4.8), after the same checks:
the caller sees the Service in its netmap, and the host's packet filter
accepts it.

### When tailworks adds a Service by default

Services are opt-in, with two defaults:

- **A workload with `"replicas"` > 1** gets `svc:<workload>` when
  `tailnet.service` is absent: a Service is how several replicas share one
  name and address. `tw deploy` prints the Service line with
  `(default for replicas > 1; \`tailnet.service: false\` turns it off)`.
- **The `mcp` template** sets `"service": true`: other apps call an MCP
  server, so it gets a stable name and address.

A single-instance workload gets no Service unless it asks for one; its
stable workload node name (`tw-<workload>`) already gives it a name that
survives redeploys and moves.

The default has the same requirements as an explicit `tailnet.service`:
the `autoApprovers.services` entry (`tw policy --apply` writes it) and an
OAuth client with Services › Write. A deploy that lacks either fails as
above, and its fix adds the way out: `"tailnet": { "service": false }`
deploys the replicas without a Service, each reached at its own workload
node. An explicit `false` always opts out; `true` or a name works as
before. On Headscale, which has no Services, the default doesn't apply
(the replicas deploy without one, and no error), and `tw init --template
mcp` leaves the template's `"service": true` out; only an explicit
`tailnet.service` is refused with `profile_unsupported`.

### Replicas: one stateless workload on several hosts

```jsonc
{
  "name": "web",
  "replicas": 3,                       // 1..16, default 1
  "tailnet": { "tags": ["tag:tw-wl-web"] }  // svc:web by default; "service": false for none
}
```

This is Cloudflare's split. A plain Worker is stateless, so it can run in
many places. A Durable Object must run in exactly one place, so **only
stateless bundles may have replicas**: no DO classes, or every class marked
`"fence": "never"`. Anything else is refused with `400 bad_bundle`, both at
the preflight and at the deploy.

- **Model:** replica *i* is deployed as its own workload,
  `<workload>--r<i>` (`web`, `web--r2`, `web--r3`). Each replica keeps its
  own lease and epoch, deployment record, assignment, workload node and
  identity, so all the single-host machinery (fencing, kill, ready,
  credentials) applies unchanged. `"replicas": 1` is exactly the old
  behavior. The `_workload` namespace records the group: `replicaOf` on
  replicas 2..N, and `replicas` on the workload itself.
- **Placement:** each replica goes on a distinct live host that offers the
  tier, sticking to its current host on redeploy. If there aren't enough
  hosts, the deploy fails with `503 no_host` ("replicas: 4 needs 4 distinct
  live hosts") before anything is written. `--host` can't be combined with
  replicas.
- **Service:** all replicas host the same Service, which belongs to the
  workload: `svc:<workload>` by default ([above](#when-tailworks-adds-a-service-by-default)). Each host gates its own advertisement on its replica's health
  (above), so a stalled or failing replica drops out on its own. With
  `tailnet.https`, each host gets the Service certificate on its own
  ([above](#https-on-the-service-name)).
- **Lifecycle:**
  - a redeploy with a smaller count undeploys the extra replicas, and
    undeploying the workload undeploys them all;
  - a replica can't be deployed by its own name (`409 replica_conflict`);
  - a name ending in `--r<n>` (n ≥ 2) belongs to replicas: a workload
    that is not a replica can't be deployed under one, nor can a preview
    (`--preview-alias pr7--r2`), with the same
    [`409 replica_conflict`](errors.md#replica_conflict). tailworks tells
    a replica by its name where it has nothing else: a replica's R2
    objects are stored with its workload's. A workload that an earlier
    release deployed under such a name keeps deploying until it is
    undeployed; rename it when you can;
  - a replica name that such an older, separate workload still uses is
    refused to the replica, also with `409 replica_conflict`;
  - `tw deploy` waits for every replica and prints
    `✓ replicas 3 · web@h1, web--r2@h2, web--r3@h3`.
- **Routing:** in the measured runs, Tailscale sent every fresh connection
  from one client to the same Service host (20 of 20). Replicas give
  failover and spread load *across clients*, not round-robin per
  connection.

For one-leader-at-a-time work among replicas (leader election), see
[locks.md](locks.md#leader-election-among-replicas).

Not done: the Cloudflare-style split for DO apps, where the Worker is
replicated and its DOs stay single-homed, with stubs forwarded to the
owning host.

## mgmt replicas (`svc:tw-mgmt`)

Replicas run `tw-mgmt` directly, not `tw up`. Moving an existing install's
store to Postgres first, and what each replica needs, is in
[postgres.md](postgres.md#several-mgmt-replicas-ha).

```sh
# each replica (tw-mgmt-1, tw-mgmt-2, …); -tsnet-authkey-file only for the first start
tw-mgmt -db-file pg.dsn -custody setec -setec-url https://secrets.<tailnet>.ts.net \
  -registry-dir /mnt/shared/tw-registry \
  -tsnet-hostname tw-mgmt-1 -tsnet-service svc:tw-mgmt \
  -tsnet-control-url https://controlplane.tailscale.com \
  -tsnet-authkey-file tw-mgmt-1.authkey.env
# every host, with the join file `tw host add` wrote
tw-hostd -mgmt http://tw-mgmt.<tailnet> -join-token-file <id>.join.env
```

On Headscale, pass your Headscale URL as `-tsnet-control-url` and add
`-tsnet-tags=`: the node then advertises no tags, and its auth key carries
`tag:tw-mgmt` (ADR-015).

- **Naming:** each replica keeps its own node (`-tsnet-hostname`, e.g.
  `tw-mgmt-1`). mgmt refuses to start if the hostname equals the Service
  label, because MagicDNS would answer the node first.
- **What's served:** Service flows on `:80` reach the same
  WhoIs-authenticated handler as the node's own address. Verified:
  `/v1/whoami` through the VIP returns the caller's node ID. Not yet
  exercised end to end: a real `tw-hostd` registering and heartbeating
  through the VIP, and `tw link`. Both use the same WhoIs path.
- **Health gate:** `mgmt.ServiceGate` advertises while `Status` (the store)
  answers. It withdraws after 3 failed checks in a row (every 2 s, 2 s
  timeout), and one success restores it. On SIGTERM it withdraws before the
  listeners close. Withdrawing turns off keep-alives on the Service
  listener, so hosts' pooled connections move to another replica.
- **Policy:**
  ```jsonc
  "autoApprovers": { "services": { "svc:tw-mgmt": ["tag:tw-mgmt"] } },
  "grants": [
    {"src": ["tag:tw-host"], "dst": ["svc:tw-mgmt"], "ip": ["tcp:80"]},
    {"src": ["autogroup:admin"], "dst": ["svc:tw-mgmt"], "ip": ["tcp:80"], "app": {"github.com/rosskukulinski/tailworks/cap/admin": [{}]}},
  ]
  ```
  Create the Service definition (`svc:tw-mgmt`, `tcp:80`) in the admin
  console. `tw up --apply-policy` doesn't write `autoApprovers`.
  The admin cap in the `svc:tw-mgmt` grant counts on calls through the
  Service; a grant to `tag:tw-mgmt` counts only on calls to a replica's own
  node name.
- **Limitation:** a replica that is stalled outright (SIGSTOP, a wedged
  process) can't withdraw itself. Callers time out and retry, and a later
  connection may land on it again until control sees the node go offline.
  This is the S3 case in the multimgmt ledger.

## Measured (tailnet 1, production control, 2026-11-13)

| Check | Result |
|---|---|
| `internal/tssvc` real (`TestRealService`) | VIP answered 3.5 s after advertise; WhoIs saw the caller's node ID through the VIP; after withdraw the next fresh request failed (within one 3 s timeout); re-advertise answered in 14 ms |
| E2E-SVC (`make e2e-svc`, tailworks CLI) | `tw deploy` created the definition (owner comment, VIPs). First call through the VIP 11.1 s after deploy, caller = the client node. Redeploy kept the same VIPs and was served again at once. `tw kill` of the workload node: the VIP stopped answering on the next request (≤ 3 s). `tw down`: 0 leftover devices/keys; definition kept |
| E2E-REPLICAS (`TestE2EReplicas` in `make e2e-svc`; host A from `tw up`, host B a second `tw-hostd` joined with `tw host add`) | `replicas: 2` placed on both hosts. The Service answered 5.6 s after deploy, caller = the client node, 20/20 fresh connections to one replica. Stalling that replica's workerd (SIGSTOP): its host withdrew, and 5 consecutive answers came from the other replica 11.1 s later; re-advertised 0.2 s after SIGCONT. Scale to 1: the second replica was undeployed and the Service kept answering. 0 leftovers |
| H22 caps (`make e2e-svc-caps`, `TestRealServiceCaps`; tailnet 2, 2026-11-21) | Caller `tag:ttest`, host `tag:ttest-rt-svch`; one cap granted to `svc:ttest-rt-caps`, another to the host's tag. Through the VIP (IPv6 via MagicDNS, and the IPv4 VIP): `WhoIsForIP(VIP)`, `WhoIsForService` and `tssvc.WhoIs` = the `svc:` cap only; plain `WhoIs` = the tag grant's cap only. To the node's address: the tag grant's cap only, every way. With the tag grant removed (no tag-to-tag grant at all), plain `WhoIs` on the VIP flow had no caps and `tssvc.WhoIs` the `svc:` cap |
| H12 real (`make e2e-mm-svc`, 2 replicas on Postgres; needs `TW_MM_PG_DSN` pointing at a database of its own) | `svc:ttest-mgmt` answered 5.6 s after start; `/v1/whoami` through the VIP = the client node, admin. Serving replica's store reset → 5 consecutive answers from the other replica 8.2 s later; it re-advertised 0.5 s after its store came back. SIGTERM of the serving replica → steady on the other 7.7 s later |
