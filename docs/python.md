# Python Workers

tailworks runs Cloudflare Python Workers: a wrangler project whose `main` is a
`.py` module, with `"python_workers"` in `compatibility_flags`, deploys with
`tw deploy` and runs under `tw dev` as on Cloudflare. The code runs in Pyodide
inside workerd, with the same `workers` SDK (`WorkerEntrypoint`,
`DurableObject`, `Response`, `fetch`) and the same `js` interop. Design:
[ADR-055](design/adr/055-python-workers.md). What matches Cloudflare
and what doesn't: [COMPAT.md](COMPAT.md#python).

```sh
tw init my-py --template python
tw dev my-py                     # http://127.0.0.1:8787
tw deploy my-py
```

## A Worker

```jsonc
// wrangler.jsonc
{
  "name": "hello-py",
  "main": "src/entry.py",
  "compatibility_date": "2026-04-01",
  "compatibility_flags": ["python_workers"]
}
```

```python
# src/entry.py
from workers import Response, WorkerEntrypoint


class Default(WorkerEntrypoint):
    async def fetch(self, request):
        return Response("Hello from Python")
```

Bindings work as in a JavaScript Worker, through `self.env`: `vars`,
[secrets](secrets.md), [KV](kv.md), [R2](r2.md), [D1](d1.md), Durable
Object namespaces and [service bindings](wrangler.md#service-bindings-services).
Outbound `fetch()` leaves from the workload's node, so tailnet policy decides
what it can reach, as for any Worker ([COMPAT.md](COMPAT.md#fetch)).

## Who is calling

The caller's tailnet identity is in `request.cf`, as for a JavaScript Worker.
tailworks checks it before your code runs: `tailscale.caller` is present only
when hostd's seal over it verified, so it can't be forged by a client. The
`python` template ships a small `tailworks.py` with the helper:

```python
from tailworks import get_caller


class Default(WorkerEntrypoint):
    async def fetch(self, request):
        who = get_caller(request)  # None for a public request
        login = who["user"]["login"] if who and who["user"] else "anonymous"
        return Response(f"hello {login}")
```

`get_caller` returns a dict with `getCaller`'s fields from
`@tailworks/tailnet`: `nodeId`, `tags`, `hostname`, `node`, `addrs`, `user`
(`{"login": …}` for a person, `None` for a tagged node), `capMap`,
`objectId` and `traceId`. It reads `request.js_object.cf.tailscale.caller`
(in an RPC method, `get_caller(self.ctx)` reads `self.ctx.cf`, below);
copy the file into your own project to use it there.

## RPC from other Workers

Another workload can call a Python Worker's methods over a
[service binding](wrangler.md#service-bindings), as it calls a
JavaScript `WorkerEntrypoint`'s:

```python
class Default(WorkerEntrypoint):
    async def highlight(self, code, language=None):
        who = get_caller(self.ctx)  # the calling workload's node
        return {"html": render(code, language), "for": who["hostname"]}
```

```js
// the caller's wrangler.jsonc: "services": [{ "binding": "PY", "service": "my-py" }]
const r = await env.PY.highlight("print(1)", "python");
```

A public method of the `Default` class, or of a named `WorkerEntrypoint`
class (a binding with `"entrypoint": "Admin"`), can be called. Handler
names (`fetch`, `scheduled`, `queue`, …) and names starting with `_` can't.
Arguments arrive as Python values and the return value goes back as the
`workers` SDK converts them, as on Cloudflare: a returned `dict` reaches
JavaScript as a plain object with the vendored `workers-runtime-sdk`, and
as a `Map` with the SDK built in before `compatibility_date` 2026-04-21. An exception reaches the caller as an `Error` with the
Python exception in its message. `get_caller(self.ctx)` names the caller,
as `getCaller(this.ctx)` does in JavaScript: tailworks puts the verified
caller in `self.ctx.cf` for the call.

## Cron triggers, Queues and static assets

They work as for a JavaScript Worker, declared the same way in
`wrangler.jsonc`:

- **Cron triggers** (`triggers.crons`, [cron-triggers.md](cron-triggers.md))
  run the default export's `scheduled(self, controller, env, ctx)`.
  `controller.cron`, `controller.scheduledTime` and `controller.noRetry()`
  work; an exception marks the run failed.
- **Queues** ([queues.md](queues.md)): a producer binding's `send()` and
  `sendBatch()`, and a consumer runs the default export's
  `queue(self, batch, env, ctx)`. Per-message `ack()` and `retry()`, and
  `ackAll()` / `retryAll()` on the batch, are applied as on Cloudflare; an
  exception retries the messages it didn't ack.
- **Static assets** (`assets`, [wrangler.md](wrangler.md#assets)) are served
  in front of the Worker, with `env.ASSETS.fetch()` in Python code.

```python
class Default(WorkerEntrypoint):
    async def scheduled(self, controller, env, ctx):
        print("cron", controller.cron)

    async def queue(self, batch, env, ctx):
        for m in batch.messages:
            print(m.body)
            m.ack()
```

## Workflows

A Python `WorkflowEntrypoint` runs on the same engine as a JavaScript
[Workflow](COMPAT.md#workflows), declared the same way:

```jsonc
// wrangler.jsonc
"workflows": [{ "name": "refund", "binding": "REFUND", "class_name": "Refund" }]
```

```python
from js import Object
from pyodide.ffi import to_js
from workers import Response, WorkerEntrypoint, WorkflowEntrypoint


class Refund(WorkflowEntrypoint):
    async def run(self, event, step):
        @step.do("look up")
        async def look_up():
            return {"amount": event["payload"]["amount"]}

        @step.do("quote", depends=[look_up])
        async def quote(order):
            return order["amount"] * 100

        cents = await quote()
        await step.sleep("cool off", "10 seconds")
        ev = (await step.wait_for_event("approve", "approval", timeout="24 hours")).to_py()
        return to_js({"cents": cents, "approver": ev["payload"]["approver"]},
                     dict_converter=Object.fromEntries)


class Default(WorkerEntrypoint):
    async def fetch(self, request):
        i = await self.env.REFUND.create(to_js({"params": {"amount": 50}},
                                               dict_converter=Object.fromEntries))
        return Response(i.id)
```

`step.do` (with `depends`, `concurrent` and `config` retries), `step.sleep`,
`step.sleep_until` and `step.wait_for_event` work as on Cloudflare, and the
instances live in the workload's Durable Object storage, so they survive a
hostd restart. The binding's `create`, `create_batch` and `get`, and an
instance's `status`, `pause`, `resume`, `terminate`, `restart` and
`send_event`, are the `workers` SDK's. As on Cloudflare, a `dict` that
`run()` returns must be converted (`to_js(…,
dict_converter=Object.fromEntries)`, as above); a step's return value is
converted for you. With the SDK built in (before `compatibility_date`
2026-04-21) an instance's methods return the binding's promise unawaited,
so `await (await instance.status())`; the vendored `workers-runtime-sdk`
awaits it.

[Approvals](approvals.md) work as in JavaScript: a wait for an `approval`
or `approval-*` event is listed (`tw approve`, the admin UI), and only a
tailnet identity holding the approve grant can decide it. The Workflow sees
the approver's verified identity in the event's `payload.approver`. App code
can't send an approval: `send_event` with such a type fails with
`approval_requires_identity`, and an `approver` in any other event's
payload is removed. tailworks runs the class through a generated JavaScript
Workflow class that forwards each run to it, so these rules are the same
code as for a JavaScript Workflow
([ADR-057](design/adr/057-python-workflows.md)).

## Durable Objects

A Python `DurableObject` class works with its storage (`self.ctx.storage`,
KV and SQL), RPC methods, `fetch` and the WebSocket hibernation API.

```python
from workers import DurableObject, Response, WorkerEntrypoint


class Counter(DurableObject):
    async def increment(self):
        n = (await self.ctx.storage.get("n") or 0) + 1
        await self.ctx.storage.put("n", n)
        return n


class Default(WorkerEntrypoint):
    async def fetch(self, request):
        n = await self.env.COUNTER.getByName("global").increment()
        return Response(str(n))
```

A Python class left out of `tailnet.objects` (or with `"node": false`) is
an **internal object**: no tailnet node of its own, reached through the
Worker's `env`, its egress leaving as the workload.

### Objects with a node

List the class in `tailnet.objects` with tags, and each of its objects gets
a tailnet node of its own, as a JavaScript Durable Object does:

```jsonc
// tailworks.jsonc
{ "tailnet": { "objects": { "Agent": { "tags": ["tag:tw-agent"] } } } }
```

- **Ingress:** the object answers on its own node (`<object>.<tailnet>.ts.net`),
  with the verified caller in `request.cf` (`get_caller(request)`), and at
  `/_tw/o/Agent/<name>/` on the workload's node.
- **Egress:** the object's `fetch()` leaves as **the workload's node**, as in
  JavaScript's plain-DO mode (`"egress": "workload"`). `"egress": "object"`
  (per-object egress) is refused for a Python class.
- **Storage** stays the class's own, so listing a class that was internal
  keeps its objects' data.
- `ttl` works; `public` is refused for a Python class.

A platform Durable Object fronts each object
([ADR-059](design/adr/059-python-do-node.md)). Before any Python code
runs for a name, hostd must know the object or have admitted its creation
([create admission](create-admission.md)), so `self.env.AGENT.getByName(name)`
reaches an existing object but never creates one. Create objects
explicitly with `tailnet()` from the template's `tailworks.py`, which calls
the platform's tailnet API with the same rules as JavaScript's
`ctx.tailnet`:

```python
from tailworks import tailnet


class Default(WorkerEntrypoint):
    async def fetch(self, request):
        # The request's create ticket admits the name, as a JavaScript
        # Worker's env does.
        agent = await tailnet(self.env, request).get(self.env.AGENT, "Agent", "alice")
        return await agent.fetch(request)


class Agent(DurableObject):
    async def fetch(self, request):
        tn = tailnet(self.env, obj=self)  # this object acts as itself
        child = await tn.spawn("Agent", "alice-helper")  # a child with its own node
        await tn.ready("Agent", "alice-helper")
        return Response(json.dumps(await tn.self()))
```

| `tailnet(env, request)` / `tailnet(env, obj=self)` | Like |
|---|---|
| `await tn.admit(cls, name)`, `await tn.get(ns, cls, name)` | the guarded `env` of a JavaScript Worker or object |
| `await tn.spawn(cls, name, caps=, ttl=, principal=)`, `await tn.ready(cls, name)` | `ctx.tailnet.spawn()` and its `ready` |
| `await tn.kill(reason=, cascade=, target=(cls, name))` | `ctx.tailnet.kill()` |
| `await tn.self()`, `await tn.audit(records)` | `ctx.tailnet.self()`, `audit()` |

A refusal raises `TailnetError` with the platform's code
(`create_not_admitted`, `killed`; [errors](errors.md)). A cron run or a
queue batch has no request, so it reaches existing objects but can't
create one. `ctx.tailnet.connect()` and `ctx.tailnet.fetch()` have no Python
form: use `fetch()` (it leaves as the workload).

**Kill.** `tw kill` of a Python object stops it: every later call (its own
node, `/_tw/o`, `env`) answers `killed`, its alarm is deleted (an alarm
handler running at the kill deletes the alarm again as it returns), and
its hibernatable WebSockets are closed. A WebSocket accepted with
`ws.accept()` instead of `ctx.acceptWebSocket()` is not tracked by the
runtime and isn't closed, as in a JavaScript plain-DO object.

When an app has a class with a node, its Python side runs with
`disable_ctx_exports`, so `self.ctx.exports` isn't available: it would reach
the class's objects around the platform's checks. Such an app can't set
`enable_ctx_exports` (`tw deploy` refuses it, `bad_bundle`). An app with
no class with a node keeps `self.ctx.exports`.

[Egress modes](egress-modes.md) compares this with JavaScript's modes.

## Modules and files

There is no bundler. `tw deploy` ships, as pywrangler does:

- every file under the directory of `main` (`src/` for `src/entry.py`):
  `.py` files as Python modules named relative to it (`import helper` for
  `src/helper.py`), and the rest as files your code can read
  (`Path(__file__).parent / "page.html"`). `__pycache__`, `.pyc` files,
  dot-directories, `node_modules` and `venv` are left out.
- the vendored packages in `python_modules/` (next to `main`, else at the
  project root), under `python_modules/`.

## Packages

Packages are vendored at build time and shipped with the Worker, never
installed on a host. Vendor them with Cloudflare's tooling, then deploy:

```sh
uv run pywrangler sync     # writes python_modules/ from pyproject.toml
tw deploy
```

What pywrangler vendors works, compiled packages included: it resolves
packages for Pyodide, so a package with native code ships as Pyodide's
WebAssembly build of it (`pydantic-core` under FastAPI, and Pillow, are
tested; [Cloudflare's examples](COMPAT.md#upstream-examples-python-workers)
also run Django, Flask, httpx/requests and the Python MCP SDK). Nothing is
fetched at run time, so a package that isn't vendored isn't there.
`tw deploy` warns when `pyproject.toml` or
`requirements.txt` declares packages and there is no `python_modules/`.

From `compatibility_date` 2026-04-21 the `workers` SDK itself is a package
(`workers-runtime-sdk`, which `pywrangler sync` vendors). Without it,
`tw deploy` refuses a Worker that imports `workers` and says how to fix it:
vendor it, add `"disable_python_external_sdk"` to `compatibility_flags`, or
use an earlier date. The template uses 2026-04-01, which has the SDK built in.

## Pyodide on the host

workerd needs a Pyodide bundle to start a Python Worker. tailworks pins the
bundles the pinned workerd uses, by SHA-256 (`internal/pyodide`). The first
Python deployment on a host fetches them once into the host's bundle
directory (`tw-hostd -pyodide-dir`, default `<data-dir>/pyodide`; `tw dev`
uses the per-user cache, `~/Library/Caches/tailworks/pyodide` on macOS and
`~/.cache/tailworks/pyodide` on Linux) and checks each digest. workerd then
reads them read-only: its sandbox gains read access to that one directory and
nothing else, and it never downloads anything itself.

On the **microVM tier** the guest image carries the same pinned bundles, in
`/usr/share/tailworks/pyodide` on its read-only root filesystem
(`guest/build-image.sh`), so the guest, which has no network, has them at
boot. (The host fetches them too, once, to make the snapshot it sends to
the guest: [Cold starts](#cold-starts).) A Python Worker takes more memory
than a JavaScript one: about 250 MiB for workerd with one Python Worker
and one Durable Object, against about 30 MiB without Python. That fits the
default 512 MiB guest (`tw-hostd -vm-mem-mib`), with less room left for the
objects' own data than a JavaScript workload has.

### Cold starts

A Python Worker starts from a Pyodide memory snapshot. Which one follows
its compatibility date and flags, as on Cloudflare:

- **Dedicated snapshot**: for an app whose `compatibility_date` is
  2025-10-16 or later, or that sets `python_dedicated_snapshot`. It is
  taken once per deployment after the app's top level (its imports and
  globals) has run, so a cold start skips both Pyodide's start-up and the
  app's imports. The top level runs once, at deploy, as on Cloudflare, not
  at every cold start. With the FastAPI example, a cold start answers
  after about 0.2 s instead of 1.5 s on the process tier.
- **Baseline snapshot**: for any other app, including one that sets
  `disable_python_dedicated_snapshot`. It is Pyodide's memory right after
  start-up, before any of the app's files are loaded, so the app's top
  level runs at every cold start. It saves about 0.6 s.

**Making a dedicated snapshot.** hostd makes it at the deployment's first
start on a host, by running the app's top level once:

- **Sandbox.** The run is a one-off workerd under the same sandbox as the
  serving one. It may write only its own work directory. It has no
  network, and under Landlock no unix sockets.
- **What the top level can reach.** It sees the app's real bindings,
  vars and secrets. workerd allows no I/O at the top level (no `fetch()`,
  no binding or storage calls, no timers), as on
  Cloudflare. So the top level can read `env` values and compute, and
  nothing else.
- **What ends up in the snapshot.** Whatever the top level keeps in a
  global, including an `env` value it read, is in the snapshot. A top
  level that tries I/O, or keeps a JavaScript object in a global, fails
  the run. The deployment then starts from the baseline and logs why.
- **Cost.** The run takes about a second, once per deployment and host.
  The deployment's first start waits for it; later starts don't.

**Who can use a dedicated snapshot.** A dedicated snapshot holds the app's
code and state, so it belongs to one workload and deployment:

- **Storage.** It lives in the workload's own state directory on the host,
  never in the shared Pyodide directory.
- **Binding.** It is bound by SHA-256 to the tenant, the workload, the
  deployment, the Python code, flags, vars and secrets, and the workerd
  build. A changed secret makes a new one.
- **Checking.** hostd checks it before every start. One that doesn't match
  is removed and made again, never loaded.
- **Access.** Only that workload's workerd can read it, and it can't write
  it.
- **Lifetime.** A redeploy replaces it, and undeploying the workload
  removes it.

**Making the baseline.** hostd makes it the first time it's needed, in a
one-off workerd run under the same sandbox that runs no tenant code. That
takes about a second, once per workerd version and compatibility
date/flags.

- **No tenant data.** One copy serves every app on the host with the same
  date and flags.
- **Storage.** It lives in `<pyodide dir>/snapshots/`, which workerd can
  read but not write.
- **Checking.** Its SHA-256 is checked before every start.

**In a microVM**, hostd sends the snapshot (dedicated or baseline) in the
VM's bundle with its SHA-256, and guestd checks the file before the
guest's workerd loads it. A snapshot only fits the workerd build that made
it, so hostd sends one only when its own workerd is the guest image's (the
image's `manifest.json`). To make it, a microVM host also fetches the
pinned bundles once, like a process-tier host.

**`tw dev`** uses the baseline for every app, like `wrangler dev`, which
doesn't snapshot either: a reload doesn't pay for a deploy-time run. So
under `tw dev` the top level runs at every start.

If no snapshot can be had (another workerd build in the guest image, no
bundles on the host, a failed run or check), the Worker starts without
one. Its top level then runs at start, as it would on Cloudflare without
a snapshot. The design and the measurements are in
[ADR-058](design/adr/058-python-snapshots.md).

### Offline hosts

On a host with no internet access, copy the bundles into the directory before
the first Python deployment. The file names and digests are in
[`internal/pyodide/bundles.txt`](../internal/pyodide/bundles.txt); each file is
at `https://pyodide-capnp-bin.edgeworker.net/<file name>`. A missing or
corrupt bundle fails the deployment with `python_unavailable`
([errors.md](errors.md#python_unavailable)).

### Updating the pins

The bundles follow the workerd pin. When a workerd bump changes them,
`internal/pyodide:TestBundlesMatchWorkerd` fails; add the new bundle's name,
SHA-256 and size to `internal/pyodide/bundles.txt`. The process tier and the
guest image build both read that file, so a change to it is a guest input
change and needs a new guest image.

## Limits

Not supported for Python Workers yet; `tw deploy` and `tw dev` refuse each
one with a message naming it:

- containers;
- `--wrangler` and `--from-wrangler-out`: they bundle JavaScript.

A named entrypoint of a Python Worker (a binding with `entrypoint`) answers
RPC calls but not `fetch()`, which gets `service_not_found`; bind the
default entrypoint for `fetch()`. The generated main module is named
`_tw_main.py`, so the app can't have a module of that name, and its main
module can't define a `TailworksRpc`. A Python Workflow class can't be
named starting with `__TW`. A Durable Object class with a node gets a
`_tw_kill` method from that module (the platform calls it on a kill), and
Python code can't call methods starting with `_tw` on such an object.

Also different from Cloudflare:

- A dedicated snapshot is made at the deployment's first start on each
  host, not at upload, and `tw dev` uses the baseline
  ([Cold starts](#cold-starts)).
- Packages come only from `python_modules/`, never downloaded at run time.
