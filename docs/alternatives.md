# Alternatives to tailworks

Where tailworks fits next to other ways to run Workers-style code and to
give agents a network identity, and when to pick something else.

**Facts about other projects are as of 2026-12-12**, each taken from the
source linked in its row. They go stale quickly; the linked source wins
over this page. "Not stated" means the linked source doesn't say, not that
the answer is no. If a row is wrong or out of date, please
[open an issue](https://github.com/rosskukulinski/tailworks/issues).

tailworks is a personal project by Ross Kukulinski, who leads product at
Tailscale. It is not a Tailscale product and is not endorsed by Tailscale
Inc. or Cloudflare. The descriptions of their products below come from
their public pages only.

## What tailworks adds to stock workerd

tailworks runs your code on unmodified
[workerd](https://github.com/cloudflare/workerd), so the Workers and
Durable Objects APIs are Cloudflare's own implementation
([COMPAT.md](COMPAT.md) lists what works). What it adds is identity on a
network you control. Every workload and every Durable Object instance is
its own node on your tailnet, with its own name and tags
([concepts](concepts.md#object)). From that follow the rest:

- **Callers are identified by the network.** `getCaller()` returns the
  WireGuard peer's user or tags; there are no bearer tokens between
  workloads ([security model](security-model.md#identity-wireguard-not-tokens)).
- **Grants authorize at the level of a tool.** Your tailnet policy decides
  who may reach which object, what each object may reach, and which MCP
  tools a caller may run ([COMPAT.md](COMPAT.md#mcp)).
- **Sub-agents are narrowed.** An object created with `ctx.tailnet.spawn()`
  gets at most its parent's grants ([concepts](concepts.md#sub-agent)).
- **Kill is per node.** `tw kill` takes an object and its sub-agents off
  the tailnet ([concepts](concepts.md#kill)).
- **Approvals are decided by a tailnet identity**, not by whichever code
  holds a binding ([approvals.md](approvals.md)).
- **The audit trail is hash-chained**, so truncation and gaps show
  ([security model](security-model.md#secrets-and-state)).

Self-hosted workerd's own list of services on
[workerd.dev](https://workerd.dev/) has none of these: it covers running
Workers, Durable Objects and their bindings, not who may call an object or
what it may reach.

That is the whole claim. tailworks is not a faster or more scalable way to
run Workers, and several of the projects below are ahead of it on storage
durability and scale.

## Comparison

"Per-workload network identity" means: does each Worker, or each Durable
Object or actor, appear to the services it calls as its own principal on
the network, so that a network policy can tell one from another?

| | Self-hosted | Workers API | Per-workload network identity | Durability model | Licence | Source |
|---|---|---|---|---|---|---|
| **tailworks** | Yes: macOS or Linux hosts on a Tailscale or Headscale tailnet | Stock workerd; surface by surface in [COMPAT.md](COMPAT.md) | Yes: a tailnet node per workload and per Durable Object | Durable Object storage is on one host's disk with no replication. D1 and KV writes and the R2 index are journaled to the control plane and survive a host loss; failover is manual ([COMPAT.md](COMPAT.md#do-storage)) | BSD-3-Clause | this repo |
| **workerd on its own** | Yes: `npx workerd serve ./app/wrangler.json`, or the `cloudflare/workerd` Docker image; several instances pointed at one object store bucket form a cluster (experimental). Cap'n Proto config remains for full control | The reference implementation; reads a `wrangler.json` directly. workerd.dev lists Workers, Durable Objects and Facets as supported, and KV, Queues, D1, R2, Workflows, Cron Triggers, static assets, the Cache API, Secrets Store, Rate limits, Dynamic Workers and Python Workers as experimental. Of these, tailworks doesn't offer tenant code [Facets](COMPAT.md#facets), [Dynamic Workers](COMPAT.md#worker-loaders), [Rate limits](COMPAT.md#ratelimits), [Secrets Store](COMPAT.md#secrets-store) or the [Cache API](COMPAT.md#cache-api) | No. Cluster peers authenticate with a shared cluster key; the README says peer traffic is "unencrypted" and to run peers "on a private network (VPC, WireGuard, Tailscale)" | A SQLite database per object, on local disk or, in a cluster, in the bucket. "Each Durable Object has one leader at a time, any process can take a request for it, and when a leader dies another process picks its objects up from the bucket", and "workerd acknowledges a write only after the bucket holds it". "Clusters are experimental." | Apache-2.0 | [workerd.dev](https://workerd.dev/), [guarantees](https://workerd.dev/docs/guarantees/), [README](https://github.com/cloudflare/workerd) |
| **celld** | Archived on 2026-12-10. Its README: "There will be no more releases of celld. We are merging our celld efforts into workerd." | See the workerd row | Not applicable | Not applicable | Not stated: the archived repository holds only its README | [README](https://github.com/denoland/celld) |
| **OpenOrange** | Yes: you run the Rivet control plane and worker-node containers (the README also lists Rivet Cloud, fully managed, and a mode that Rivet operates in your cloud account) | A reimplementation: it "implements the Workers API on Node.js" and "does not run workerd". Reads your wrangler config. KV, D1, Queues, Cron Triggers, Hyperdrive and Rate Limiting are listed as drop-in; Durable Objects, Workflows, Cache and the Worker Loader as partial | Not stated | Each Durable Object is a Rivet Actor with its own SQLite database; "S3 stores each object's SQLite data" | Apache-2.0 | [README](https://github.com/rivet-dev/open-orange) |
| **Rivet** | Yes ("S3 is the only dependency"); also a managed cloud, and a control plane in your own VPC | No: its own actor API (RivetKit) on Node.js and Bun (and Rust). The README calls it "an open-source alternative to Cloudflare Durable Objects" | Not stated. Clients get JWTs scoped to the actors they may reach | SQLite per actor, backed by S3 or another object store; "If a node goes down, its Actors move elsewhere with their state intact" | Apache-2.0 | [README](https://github.com/rivet-dev/rivet) |
| **Cloudflare Mesh + Workers VPC** | No: a Cloudflare service. You run connectors on your machines, and "All Mesh traffic routes through Cloudflare's global network" | Yes: Workers on Cloudflare reach your private network through a Workers VPC binding (Workers VPC is in beta) | Not today. "the target service sees a Worker making a request. It doesn't know which agent is calling". Identity-aware routing, where "eventually each agent gets a distinct identity", is described as being built | Not applicable (a network product; storage is Cloudflare's) | Service; open source not stated | [Mesh announcement, 2026-04-14](https://blog.cloudflare.com/mesh/), [Workers VPC docs](https://developers.cloudflare.com/workers-vpc/) |
| **Cloudflare Agents SDK on Cloudflare** | Not stated. The SDK is built for Cloudflare's network ("No infrastructure to manage"). Its core also runs on tailworks ([COMPAT.md](COMPAT.md#agents-sdk)) | Yes: "Each agent is a Durable Object" | As Workers on Cloudflare (the row above) | Cloudflare's Durable Object storage. Cloudflare's 2024 description: each change is forwarded to five followers and confirmed once three have it, and responses are held until then | SDK: MIT. Platform: service | [Agents docs](https://developers.cloudflare.com/agents/), [SDK repo](https://github.com/cloudflare/agents), [storage post, 2024-09-26](https://blog.cloudflare.com/sqlite-in-durable-objects/) |
| **Coolify, Dokploy** (run it in a container) | Yes | No. They deploy containers, databases and Compose stacks, not Workers. You could run workerd in a container yourself | Not stated | Whatever the container and its volumes give you; not verified | Coolify: Apache-2.0. Dokploy: Apache-2.0, with a separately licensed `/proprietary` directory | [Coolify](https://github.com/coollabsio/coolify), [Dokploy](https://github.com/Dokploy/dokploy), [Dokploy licence](https://github.com/Dokploy/dokploy/blob/canary/LICENSE.MD) |
| **Tailscale tsnet, tsidp, Aperture** | tsnet is a Go library you embed; tsidp is a server you run on your tailnet; Aperture: you sign up for it, and whether you can run it yourself is not stated | No. These are identity and network building blocks, not a Workers runtime | Yes, for a program you write: tsnet "lets you embed Tailscale inside a Go program", which then joins the tailnet as its own device | Not applicable | tsnet (in `tailscale/tailscale`) and tsidp: BSD-3-Clause. Aperture: not stated | [tsnet](https://tailscale.com/kb/1244/tsnet), [tsidp](https://github.com/tailscale/tsidp), [Aperture](https://tailscale.com/docs/aperture), [agent connectivity](https://tailscale.com/use-cases/secure-ai-agent-connectivity) |

### What each is better at

- **workerd on its own** is the smallest thing that runs a Worker. If no
  per-object identity and your own process supervision are enough, you
  don't need anything on top. Its experimental cluster mode has multi-node
  Durable Objects with their storage in a shared bucket, which tailworks
  does not: if you need an object to survive the loss of a host without
  manual steps, look there first ([workerd.dev](https://workerd.dev/)).
  Its README warns that "workerd is not a hardened sandbox" and says to run
  possibly-malicious code inside a virtual machine or another sandbox; that
  applies to tailworks' process tier too
  ([Isolation tiers](security-model.md#isolation-tiers)).
- **celld** is archived and will have no more releases. Its authors joined
  Cloudflare ([announcement, 2026-10-09](https://blog.cloudflare.com/deno-joins-cloudflare/)),
  and its README says they are merging their celld efforts into workerd.
- **OpenOrange** targets AWS, Google Cloud, Azure or your own servers with
  storage in S3, and lists bindings tailworks doesn't have (Hyperdrive,
  pluggable Workers AI). It runs on Node.js rather than
  workerd, so check its compatibility pages against the APIs you use.
- **Rivet** is the choice when you want actors and don't need the Workers
  API: a general actor platform with S3-backed storage and a managed
  option.
- **Cloudflare Mesh with Workers VPC** keeps your code on Cloudflare's
  network, with Cloudflare's scale, storage durability and products, and
  still reaches private services. If you are happy on Cloudflare and need
  private connectivity more than per-agent identity, it is less to run.
- **The Agents SDK on Cloudflare** is where the SDK is developed and where
  all of it works, including the parts tailworks lacks (`subAgent()`,
  `env.AI`, email, browser).
- **Coolify and Dokploy** run any container, in any language, with
  databases and one-click services. If your app isn't written for Workers,
  they fit better than any row above.
- **tsnet, tsidp and Aperture** are the pieces to use when you are writing
  your own Go service or agent and want it on your tailnet directly:
  tsnet for the node, tsidp (which its README calls "an experimental, work
  in progress, community project") as an OIDC/OAuth provider backed by
  tailnet identity, Aperture as "a centralized AI gateway". tailworks
  itself is built on tsnet ([concepts](concepts.md#node)); it is the
  Workers and Durable Objects runtime on top, so you don't embed tsnet in
  each agent yourself.

## Upstream: workerd and multi-node Durable Objects

tailworks runs stock workerd, the published release pinned in
[COMPAT.md](COMPAT.md#sdk-conformance-process-tier), and intends to keep doing so. It
does not aim to build a competing distributed Durable Objects layer.

Cloudflare has said it will make "workerd self-hosting a first-class
supported way to build and run apps using the Workers programming model",
merging code and ideas from celld into workerd
([2026-10-09](https://blog.cloudflare.com/deno-joins-cloudflare/)). celld
has since been archived, and [workerd.dev](https://workerd.dev/) describes
workerd's cluster mode: "Point several workerd processes at one object
store bucket and they form a cluster. Each Durable Object has one leader at
a time, any process can take a request for it, and when a leader dies
another process picks its objects up from the bucket. The bucket is the
coordinator: no membership protocol or consensus service. Clusters are
experimental." tailworks does not use it yet.

The intent: when multi-node Durable Objects are a supported part of
workerd, tailworks adopts them for storage and placement, and keeps doing
the part upstream doesn't: a tailnet identity per workload and per object,
grants, kill, approvals and audit. This is an intent, not a schedule.

Until then, the storage story is single-host
([COMPAT.md](COMPAT.md#do-storage)):

- A Durable Object's storage is a directory on the host that runs it.
  Nothing replicates it, and it doesn't move with the workload.
- D1 and the other platform stores journal each write to the control
  plane, so they survive a host loss. Whether that is the right design is
  open in
  [#38](https://github.com/rosskukulinski/tailworks/issues/38).
- [#297](https://github.com/rosskukulinski/tailworks/issues/297) is a
  spike on replicating Durable Object SQLite storage with the workerd
  tailworks runs today.

## When not to use tailworks

- **You need edge scale.** tailworks runs on machines you own, in the
  places you put them. There is no global network, no automatic placement
  near users, and `request.cf` has no `colo` and, unless you supply a GeoIP
  database, no geolocation ([COMPAT.md](COMPAT.md#fetch)). Use Cloudflare.
- **You need Durable Objects to survive a host loss today.** Object
  storage is on one host with no replication, and failover is manual
  ([COMPAT.md](COMPAT.md#do-storage), [locks](COMPAT.md#locks)). workerd's
  experimental cluster mode, Rivet and Cloudflare all replicate object
  storage or keep it in object storage.
- **You write Python Workers that need Cloudflare-only pieces.** Python
  Workers run ([python.md](python.md)), with Durable Objects, KV, R2 and D1
  cron triggers, Queues, static assets and packages vendored by
  pywrangler, and Workflows, on both isolation tiers. A Python Durable
  Object with a node of its own egresses as the workload.
- **You are building a public SaaS.** tailworks identifies callers by
  tailnet identity, so its model fits internal tools and agents. Public
  routes exist, as opt-in paths over Tailscale Funnel
  ([public-ingress.md](public-ingress.md)), but a public request has no
  caller identity, and the default process tier is not a boundary for code
  you don't trust ([security model](security-model.md#isolation-tiers)).
- **You depend on Workers AI**, or on Vectorize, Browser Rendering, Email
  or Hyperdrive. tailworks has none of these bindings
  ([COMPAT.md](COMPAT.md#workers-ai)). For models, it expects an LLM
  gateway on your tailnet.
- **You don't want a tailnet.** Everything above depends on Tailscale or
  [Headscale](headscale.md). Without one, tailworks adds nothing over
  workerd on its own.
