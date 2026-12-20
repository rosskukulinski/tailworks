# The Node runtime (opt-in, `"runtime": "node"`)

ADR-022: some agent SDKs need a real Node.js (`node:vm`, child processes,
native modules) and cannot run in workerd. Tailworks runs those as **one supervised
`node` process per deployment with one tailnet identity** (the workload
node). There are no per-object nodes in this runtime. A Node process costs
~70 MB (plain app) to ~320 MB (Vercel Workflow + AI SDK) of RSS, against a
few MB per workerd isolate, so it suits a few long-lived services per tenant,
not one per object.

```jsonc
// tailworks.jsonc
{
  "name": "my-svc",
  "runtime": "node",
  "main": "src/server.ts",          // bundled to dist/server.mjs by create-tailworks build-node
  "node": {
    "health": "/healthz",           // optional: any HTTP answer on "/" (the default) already counts as up
    "listen": "tcp",                // tcp: PORT on 127.0.0.1 (default) | unix: TW_SOCKET, keeps AF_UNIX (see "Linux sandbox limits")
    "env": { "LOG_LEVEL": "info" }, // TW_* is reserved
    "args": ["--enable-source-maps"]
  },
  "tailnet": { "tags": ["tag:tw-wl-my-svc"] }
}
```

`tw init my-svc --template node-workflow`, `npm install`, `tw deploy`.
hostd runs `node` from PATH (`tw-hostd -node /path/to/node` or `$TW_NODE`
to pin it). Node ≥ 24 is required for `NODE_USE_ENV_PROXY`.

## Ingress: the verified caller

```
caller ─WG─▶ workload node (netd: WhoIs, strips every inbound x-tw-*/cf-*/forwarded header)
       ─▶ hostd ─▶ app, with  x-tw-caller: v1.<base64url(claims)>.<base64url(HMAC-SHA256(TW_CALLER_KEY, "v1." + claims))>
```

`claims = {v:1, caller:{nodeId,node,hostname,addrs,tags,user?,capMap}, objectId, workload, traceId, iat}`.
`TW_CALLER_KEY` is 32 random bytes, fresh for **every process start**, and
exists only in that process's environment. Verify with `@tailworks/node`:

```ts
import { requireCaller, getCaller, CallerError } from "@tailworks/node";
const claims = requireCaller(req);   // throws CallerError (→ 401 no_identity)
const who = getCaller(req);          // or null
```

A tailnet client can't forge the header, because netd strips it. Another local
process that dials the app's loopback port directly can't produce a valid
signature either: a missing header, a forged one, a wrong key, a skew of more
than 60 s, or a duplicate header are all rejected. Apps must verify; hostd
does not block unauthenticated local connections to the app's port.

## Egress: attributed, ADR-019

Each process gets its own HTTP proxy on `127.0.0.1:<random>`, with Basic
credentials `tw:<token>` that are fresh for every process start. hostd sets:

| env | value |
|---|---|
| `TW_EGRESS_PROXY`, `HTTP_PROXY`, `HTTPS_PROXY` (+ lower case) | `http://tw:<token>@127.0.0.1:<port>` |
| `NODE_USE_ENV_PROXY` | `1` (Node's `fetch()` and `http` honour the proxy vars) |
| `NO_PROXY` | only the app's own port (self-calls, e.g. the Workflow queue) and the proxy itself |

The proxy hands every request to netd, which dials **from the workload node**
under the M1 guard: names resolve only from the node's netmap, and loopback,
self, host IPs, link-local/metadata, 100.100.100.100 and non-tailnet
destinations are refused with a typed `403 forbidden_destination` or
`peer_not_visible`. Requests come in one of two forms:
- absolute form (`GET http://peer/…`): `@tailworks/node` `fetch`, Node `http` with
  env proxies, and an undici `ProxyAgent` with `proxyTunnel:false`. For
  `https://` targets the TLS is originated by netd.
- `CONNECT host:port` tunnels: Node's built-in `fetch()` with env proxies
  uses CONNECT even for `http://`. These are raw TCP from the node's tsnet
  (`netd.Registry.DialEgress`), still guarded and still RST on kill. To an
  internet destination, a tunnel to port 80 or 443 counts as the app's
  HTTP(S) and follows `tailnet.egress.internet`; a tunnel to any other
  port is a raw socket (`node:net`, a database driver), which needs
  `tailnet.egress.tcp` ([tailworks-jsonc.md](tailworks-jsonc.md#tailnetegresstcp)).

Helpers in `@tailworks/node`:
- `fetch(url, init)`: the egress proxy in absolute form.
- `dispatcher(undici)`: an undici `ProxyAgent`.
- `installGlobalDispatcher(undici)`: routes the global `fetch()` through the proxy.

**Undici pitfall (measured with Node 25.1 and undici 8.12):** importing the
`undici` npm package installs a plain `Agent` as the global dispatcher. Every
later global `fetch()` in the process then **silently bypasses**
`NODE_USE_ENV_PROXY` and goes straight to the host network. `make test-node`
reached 1.1.1.1 this way before the fix. If your app (or a dependency) loads
undici, call `installGlobalDispatcher(undici)` afterwards, or use
`@tailworks/node`'s `fetch`. The Vercel Workflow bundles include their own copy of
undici, so the template uses `@tailworks/node` `fetch` explicitly.

### Enforcement boundary (read this before sharing a host)

**On Linux with Landlock (ABI ≥ 4, kernel 6.7+; Ubuntu 24.04's 6.8 has
ABI 4), egress through the proxy is enforced, not cooperative.** tw-hostd
starts every Node app under its Landlock sandbox (`internal/procsb`, L2):
the app may connect only to its own app port (TCP listen mode) and its
egress proxy's port, and can't listen on anything itself (see
[Listening](#listening)). Every other TCP `connect()`, to
loopback, the LAN or the internet, fails with `EACCES` before a packet is
sent, and a seccomp filter refuses UDP, ICMP, raw, MPTCP and SCTP sockets.
So the undici pitfall above, an own dispatcher, or `net.connect` can no
longer reach anything except through netd's proxy, which attributes it to
this deployment and applies the ADR-019 guard. `make test-node` checks this
from inside the app: `net.connect` to 1.1.1.1:80 and :443 and to a
host-loopback listener all fail (`EACCES`); its own port works; egress via
the proxy is attributed as before (measured on Ubuntu 24.04, kernel 6.8,
ABI 4). Unix sockets: on ABI < 9 Landlock can't refuse a connect to a
pathname socket, so tailworks' own sockets (hostd's, mgmt's, the instance
egress sockets) refuse sandboxed peers themselves; see INSTALL.md.

**On macOS it is enforced too.** The Seatbelt profile refuses every
network operation except IPv4 TCP connects to `127.0.0.1:<proxy port>` and
`127.0.0.1:<own port>` (not `[::1]`), a bind of its own port, and unix
sockets in its own dirs; `make test-node` checks the same probes there
(`EPERM`).

**Elsewhere it is cooperative.** On Linux kernels with Landlock ABI < 4
(and under `tw-hostd -sandbox seatbelt-legacy`), a malicious or
buggy Node app can ignore the env proxies, override the global dispatcher,
or open raw sockets to loopback, the LAN, the internet or other local
services, because it is an ordinary process with the host user's network.
`tw doctor` says which case applies. What the process tier guarantees
everywhere:
- the app holds no tailnet key;
- it can't speak as any node except through the proxy, which attributes
  everything to this deployment;
- it can't forge an inbound caller.

`@tailworks/node` closes the *accidental* bypasses in-process: `enforceEgress()`
(also run by `installGlobalDispatcher()`; the `node-workflow` template calls
it at startup) patches `net`/`tls` so that any TCP connect to something
other than the proxy or the app's own port becomes a CONNECT tunnel through
the proxy (so netd's ADR-019 guard still applies and the destination still
sees this deployment's node), makes direct `dns.lookup`/`dns.resolve*` and
UDP sockets fail with `forbidden_destination`, and refuses unix sockets
other than the app's own. It runs inside the app's process, so hostile code
can undo it; it is defence in depth, not a boundary. Verified callers:
`x-tw-caller` now carries a `nonce` and `@tailworks/node` refuses a replayed
header (RT-05), plus `callerObjectId`/`lim` when the caller is a tailworks object
whose caps were narrowed by its node certificate (RT-01).

hostd makes the state visible and refuses the dangerous combination:
- `tw status` and `GET /v1/status` show `egress unenforced` for every
  Node-runtime workload on such a host; `tw doctor` warns (`node_egress`);
- a Node-runtime deployment on a host **without any process sandbox** that
  serves other tenants fails with `egress_unenforced` (and the general
  shared-host rule, `sandbox_unavailable`, applies to every process-tier
  workload there) unless the operator starts the host with
  `tw up --insecure-shared-host` (`tw-hostd -insecure-shared-host`).
  Under Seatbelt or Landlock the deployment runs; status stays honest about
  whether egress is enforced (`enforced` only under Landlock ABI ≥ 4).

The strongest boundary is the **microVM tier** (`"tier": "microvm"`, or a
tenant whose tier is microvm): the app runs inside its own VM, and the
guest's only network is hostd's gVisor gateway, which listens on the
app's egress proxy port only and resets every other connection. Egress is
**enforced** there on every host that runs the tier; see
[In a microVM](#in-a-microvm).

### Linux sandbox limits for the app's own processes

Under the Linux sandbox (Landlock + seccomp) the app runs in its own process
group and may send signals only to **itself (`process.pid`) or its own
process group** (`process.kill(0, …)` / `-pgid`), never to hostd, mgmt or
other tenants' processes. The filter names the app's pid, so this reaches
**child processes** too: a child can't `raise()`/`abort()` or signal its own
pid, and the parent can't signal a child *by pid* (`child.kill()` fails
with `EPERM`); signalling the group works. Child processes also get no
`/proc/self` of their own. Apps in TCP listen mode (the default) can't open
any AF_UNIX socket; `listen: "unix"` apps keep AF_UNIX, and a host with
such an app and a reachable system tailscaled or root microVM helper
socket is not shareable (`host_sockets` in
[security-model.md](security-model.md#when-a-host-is-shared-between-tenants)).

## In a microVM

With `"tier": "microvm"` in `tailworks.jsonc` (or a tenant whose tier is
microvm, `tw tenant set <tenant> --tier microvm`), the app runs in its own
Firecracker VM (Linux with KVM) or Virtualization.framework VM (macOS),
on the Node.js the guest image ships: Node 24 LTS, the official
nodejs.org build pinned by sha256 in `guest/inputs.sh` (`node -v` in the
app says which). hostd does not need `node` on its PATH for this. A host
without the microVM tier refuses the deployment (`tier_unavailable`); it
is never run in the process tier instead.

What stays the same: the app gets the same environment, the same signed
`x-tw-caller` (hostd signs it before the request enters the VM; the key is
in the app's `TW_CALLER_KEY`), and the same egress proxy, so
`@tailworks/node`, `getCaller()`, `node.env`, `node.args`, `node.health`
and path crons work unchanged. What differs:

| | process tier | microvm tier |
|---|---|---|
| Boundary | the host's process sandbox (Landlock + seccomp, Seatbelt) | a VM per deployment; inside it the app runs as an unprivileged user and tw-guestd (PID 1) is root |
| Egress | enforced under Landlock ABI ≥ 4 or Seatbelt, else cooperative | **always enforced**: the gateway listens only on the proxy's port (`HTTP_PROXY` is `http://tw:<token>@192.168.72.1:3131`) and resets every other connection, which hostd records (`Refused()` in the VM's status) |
| Listening | hostd's listener on `127.0.0.1:PORT` (or `listen: "unix"`) | the app listens on `PORT` (8080) on `HOST` (`0.0.0.0`), where the gateway dials it; `listen: "unix"` is refused (`bad_bundle`) |
| Heap cap | `--max-old-space-size` 2048 MiB (`tw-hostd -node-heap-mib`) | 60% of the guest's RAM (the host-wide VM size, `-vm-mem-mib`, default 512 MiB: about 290 MiB); there is no per-workload memory setting yet. A cap in `node.args` or `NODE_OPTIONS` wins |
| `TW_DATA_DIR`, `HOME` | `<data>/tenants/<t>/workloads/<w>/node` | `/run/tailworks/do`: the workload's encrypted volume, persistent across deploys and restarts (a VM crash keeps what the app fsync'd, as a disk would) |
| Secrets | the `--require` preload | refused, as for every microVM workload (`secrets_unsupported_tier`) |
| Caller key, proxy credential | fresh for every process start | fresh for every VM boot |
| Restarts | hostd restarts the process | tw-guestd restarts the process inside the VM with the same backoff; hostd restarts the VM if it dies |
| Logs | `<instance>/app.log` | the VM's serial console (`tw logs <workload>`) |
| Start | ~0.1 s plus the app's own | a cold VM boot (no warm pool for Node guests) plus the app's own |

`e2e/vm:TestNodeVM` (`make e2e-vz` on a Mac, `make e2e-vm` on Linux with
KVM) checks it end to end: the app serves, the caller header verifies,
`fetch()` reaches a tailnet peer as the workload node, a direct connect to
the internet, a tailnet peer or another gateway port is reset, and the heap
cap is applied.

## Listening

Under a sandbox, the app is reachable only through tailworks' ingress,
never on the host's LAN address, even if it ignores `HOST` and calls
`listen(PORT)` (which binds every interface). hostd owns the listener:

- **Linux (Landlock):** hostd opens `127.0.0.1:<PORT>` (or the
  `listen: "unix"` socket) and passes it to the app as fd 3. A seccomp rule
  makes every `listen()` a no-op, so a socket the app opens itself never
  listens.
- **macOS (Seatbelt):** the app may not bind or listen on TCP at all. It
  listens on a unix socket in its instance dir, which ingress dials, and
  hostd forwards `127.0.0.1:<PORT>` to that socket for the app's
  self-calls.

A preload makes this invisible to the app: `server.listen(PORT[, host])`,
`listen({ port: PORT })` and `listen(TW_SOCKET)` are pointed at hostd's
listener, and `server.address()` still reports `127.0.0.1:<PORT>`. A
listen on any other port, or a native module's own listener, fails with
`EPERM`/`EACCES` (macOS, or Linux with Landlock ABI ≥ 4). On Linux with
ABI < 4 such a listen returns 0, but the socket never listens. Without a
sandbox (`-sandbox none`) the app binds its port itself, as before.

## Cron triggers

A Node app has no `scheduled()` handler. It declares path crons in
`node.crons` (`[{"path": "/api/cron", "schedule": "0 3 * * *"}]`), and on
each schedule the host sends `GET <path>` to the app with a signed cron
header that `getCron(req)` from `@tailworks/node` verifies. See
[cron-triggers.md](cron-triggers.md#node-runtime-path-crons).

## Supervision and logs

- **Restarts.** On exit, the app restarts with exponential backoff (250 ms,
  doubling to 10 s, reset after 30 s up). It never gives up. While it is down,
  requests get a typed `503 upstream_unavailable`.
- **Secrets.** Each start gets new secrets.
- **Shutdown.** The process runs in its own process group, and stop is
  SIGTERM, then SIGKILL after 3 s, for the whole group.
- **Logs.** stdout and stderr go to `<instance>/app.log`; read them with
  `tw logs <workload>` (`-f` to follow).
- **Status.** `GET /v1/status` shows `Runtime: "node"`, `Node.{PID, Starts,
  ReadyMs, LogFile, DataDir}`.
- **Environment.** The app does not inherit hostd's environment. It gets
  `PATH`, `HOME`/`TW_DATA_DIR` (persistent:
  `<data>/tenants/<t>/workloads/<w>/node`), `TMPDIR`, `NODE_ENV=production`,
  the variables above, `TW_WORKLOAD`, `TW_DEPLOYMENT` and
  `TW_NODE_NAME`, plus `node.env` and `tw deploy --var`, and the
  workload's secrets (`tw secret put`, [secrets.md](secrets.md)) on top of
  those. Secrets are loaded into `process.env` by a `--require` preload,
  not passed in the environment, so they aren't visible to `ps -E`.
- **Deploys** are **stop-then-start**, with requests held at the gate.
  Durable runtimes such as Workflow's local World and SQLite files assume one
  process per data dir, so blue/green overlap is not used here.

## Vercel Workflow on the Node runtime

The `node-workflow` template is a plain `node:http` server with a durable
`"use workflow"` function (`workflows/support.ts`). In that function:
1. An AI SDK `WorkflowAgent` with a scripted mock `LanguageModelV4` (no LLM,
   no keys) calls two tailworks MCP tools over the tailnet: `lookup_order` and
   `refund`, on the `mcp` template.
2. The function sleeps durably (`sleep("3s")`).
3. It waits on a human-approval hook (`createHook`, resumed by
   `POST /hooks/<token>`).

- **World.** `@workflow/world-local`, the filesystem World, in
  `$TW_DATA_DIR/workflow-data`. The SDK documents it for "local development
  and testing", with an in-memory queue and single process per data dir.
  `start()` re-enqueues active runs, which is what makes kill/restart resume
  work. For self-hosted production, the SDK's supported option is
  `@workflow/world-postgres` (pg + graphile-worker). It is not used in the
  hermetic tests (no Postgres in Lima); see the gaps.
- **Build.** `create-tailworks build-node` runs the SDK's `StandaloneBuilder` (the
  builder behind `workflow build`) for `workflows/`. It copies `flow.mjs`, the
  combined workflow and step route bundle (~22 MB), and esbuilds the server
  with the SDK's step-mode SWC transform, so `start(fn)` sees `fn.workflowId`.
  This is what the Nitro, Vite and rollup integrations do.
- **Recovery.** The server must call `(await getWorld()).start()` at boot;
  otherwise in-flight runs are not recovered.
- **Model.** The mock model crosses step boundaries, so it implements the
  SDK's class serialization (`Symbol.for("workflow-serialize")`).
- **Durability.** `make test-node` kills the process with SIGKILL during the
  sleep and again while the run waits on the hook. hostd restarts it, and the
  run completes with steps from three different PIDs.

## Compatibility (M9)

| Thing | Version | Status on the Node runtime |
|---|---|---|
| Node.js | 25.1 (macOS), 24.x (Lima) | ✅ (needs ≥ 24 for `NODE_USE_ENV_PROXY`) |
| `workflow` (Vercel Workflow SDK) | 5.9.0 | ✅ `"use workflow"`, steps, `sleep`, `createHook`/`resumeHook`, kill/resume |
| `@workflow/world-local` | 5.6.2 | ✅ (single process per data dir) |
| `@workflow/world-postgres` | 5.1.1 | not tested (follow-up) |
| `@ai-sdk/workflow` `WorkflowAgent` | 2.0.123 (`ai` 7.1.1) | ✅ `generate()` with tools as steps, mock `LanguageModelV4` |
| `undici` | 8.12.4 | ✅ via `dispatcher(undici)` / `installGlobalDispatcher(undici)`; ⚠ importing it disables env proxies |
| Node built-in `fetch` / `http` with env proxies | Node 25 | ✅ (CONNECT / absolute form) |
