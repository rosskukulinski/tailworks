# ADR-python-do-node: Python Durable Objects with their own node (amends ADR-055)

**Date:** 2026-12-10
**Status:** Proposed, waiting on a decision (branch `py-do-node-425`, issue
[#425](https://github.com/rosskukulinski/tailworks/issues/425)). Amends
ADR-055 decision 3. Gets a number when it merges (AGENTS.md rule 5).

## Context

ADR-055 decision 3 makes every Python Durable Object class internal
(`"node": false`, `"egress": "workload"`), because the per-object wrapper
(`wrapFacetClass`, `wrapPlainClass` in `hostd/gen/js/tw-rt.js`) is
JavaScript and has to import the class. Decision 4 rejects a second
implementation of the guards in Python.

The issue asks whether the guards can live outside the class. A spike on
the pinned workerd (1.20261208.1, Pyodide 3.13 bundle, compatibility date
2026-04-20, `--experimental`) measured the pieces. The spike is two
workers in one config: a JavaScript "platform" worker and a Python
`tenant-py` worker, each with SQLite-backed `localDisk` DO storage.

### Measured

1. **A platform DO can front a Python DO in another service.** The platform
   binds the Python class with
   `durableObjectNamespace = (className = "Counter", serviceName = "py")`.
   A `Host_Counter` DO in the platform, with the same `Proxy` that
   `makeHost` already uses, forwards `fetch` and any RPC method to
   `env.PY_Counter.getByName(this.ctx.id.name)`. Both work, and the Python
   object's storage persists across calls.
2. **Python code can hold the platform DO as its binding.** `tenant-py`'s
   `COUNTER = (className = "Host_Counter", serviceName = "plat")`:
   `await self.env.COUNTER.getByName("x").increment(3)` from Python goes
   platform Host → Python object and returns.
3. **The create ticket reaches the Host through Python.** `cf.tw.ticket` on
   the request delivered to the Python Worker is readable as
   `request.js_object.cf.tw.ticket`. When Python forwards that request to
   a DO stub (`env.COUNTER.getByName(n).fetch(request)`), the ticket arrives
   in the Host's `fetch` and in the Python object's `fetch`. RPC calls
   carry no request, so no ticket.
4. **A JavaScript entrypoint is callable from Python as a binding.**
   `(name = "TW", service = (name = "plat", entrypoint = "TailnetApi"))`:
   `await self.env.TW.admit("Counter", "x", ticket)` returns the
   entrypoint's result as a Python `dict`, with the binding's `props`.
5. **Platform-side kill works for the gate.** A kill flag in the Host's
   storage makes `fetch` answer `killed` and RPC throw `[killed]`. The
   Python object never sees the call.
6. **A platform kill does not stop a Python object's alarm.** An alarm the
   Python object set before the kill still runs its `alarm()` (it fired 0.5
   s after the kill, and its `fetch()` from the alarm left the object). The
   Host can't reach the Python object's storage to delete it.
7. **`ctx.abort()` from Python wedges the whole Python worker.** A
   generated `_tw_kill` RPC method on the Python class (underscore names
   are callable over RPC) that calls `self.ctx.abort("killed")` aborts that
   call, but afterwards every request to `tenant-py` (the Worker and other
   objects) hangs until workerd's hung-request detector cancels it. So
   "abort the Python object" is not an option for objects that share
   `tenant-py`'s isolate.
8. **`ctx.exports` bypasses the Host unless it is turned off.** With the
   default flags, Python Worker code reaches the raw class with
   `self.ctx.exports.Counter.getByName("raw").increment(100)`, around the
   Host (no kill gate; still no node minted, since only the Host calls
   `ensure`). With `disable_ctx_exports` on `tenant-py`, `self.ctx.exports`
   is an `AttributeError`.
9. **The Worker Loader accepts a Python main module.** `LOADER.get(id, () =>
   ({ compatibilityFlags: ["python_workers"], mainModule: "main.py", modules:
   { "main.py": { py: … } } }))` starts a Python Worker, and
   `getDurableObjectClass("C")` of it runs as a facet of a platform DO:
   own storage, `fetch` and RPC, and a `globalOutbound` with per-object
   props. A Python facet's outbound `fetch()` arrived at
   `Egress` with `props = { name: <object> }`: per-object egress
   attribution works without wrapper code. A JS main module importing a
   `.py` module is still refused ("Module "x.py" is a Python module, but
   the main module isn't a Python module").
10. **Facets can't set alarms**, for Python as for JavaScript
    (`ctx.storage.setAlarm` → "Facets currently cannot set alarms").
    JavaScript facets get alarms through the wrapper's shim
    (`installAlarmShim`), which a Python facet has no way to load.
11. **`ctx.facets.abort()` of a Python facet is clean.** The platform aborts
    one facet; other objects keep working, and the next call starts a fresh
    instance with its storage. This holds when every object has its own
    Dynamic Worker and when all objects share one (one Worker Loader key
    for the class).
12. **Cost per object** (RSS of the workerd process on an arm64 Mac;
    `tenant-py` already running):
    - plain Python objects behind a Host: no measurable growth for 6
      objects;
    - one Dynamic Worker per object (needed for per-object egress): about
      25 to 40 MiB more per object, and about 0.7 s for each object's first
      call (Pyodide start), 20 ms warm;
    - all objects of a class in one shared Dynamic Worker: about 23 MiB
      once for the class, then no measurable growth. Its `globalOutbound`
      is fixed by the first object, so egress can only be the workload's.

### What each part of the JavaScript wrapper does, and where it could live

| Wrapper job | JS plain-DO | Can live outside a Python class? |
|---|---|---|
| `ensure` (mint the node, under create admission) | `wrapPlainClass` constructor | Yes: the platform Host (`hostAdmitted`), as for facets (1) |
| Kill gate on every entry point | `killGate`, tenant side | Yes for calls that come through the Host (5); not for an alarm already set (6), not for hibernated WebSocket events, and only with `disable_ctx_exports` (8) |
| `__tw_kill`, `__tw_intercept` | wrapper methods | Yes: the Host's own, as for facets |
| Per-object egress | facet `globalOutbound` | Yes, with one Dynamic Worker per object (9), at (12)'s cost |
| `ctx.tailnet` (spawn, kill, connect, self) | `createTailnetContext` | As a binding to `TailnetApi` (4); attested `as` only per object Dynamic Worker (props), else tenant-claimed |
| Guarded env (admission with the ticket) | `guardEnv` | No: Python gets raw bindings. Creation needs the ticket presented to hostd some other way (3, 4) |
| Alarm shim, storage and workflow shims, D1 API around store facets | wrapper | Not for a facet (10); not needed for a plain object |

## Options

**A. Platform-fronted plain object (plain-DO with a node).** For a Python
class listed in `tailnet.objects` with tags, the platform gets a
`Host_<Class>` (a variant of `makeHost` whose `hostFacet` returns the
Python object in `tenant-py` instead of a facet). `routeObject`, `kill`
and `intercept` reach it; `tenant-py`'s `env.<binding>` for that class is
the Host namespace, and the raw Python namespace is bound only into the
platform. `tenant-py` gets `disable_ctx_exports`.
- Egress: the workload node (as JS plain-DO mode). Ingress: its own node.
- `ensure`, create admission and the kill gate run in platform code, which
  is stronger than JS plain-DO mode (tenant-side wrapper).
- Storage stays the class's own `tenant-py` namespace, so making an
  internal Python class node-backed keeps its data (unlike JS, where the
  switch moves it).
- No cost per object.
- Gap: a kill can't stop an alarm already set or a hibernated WebSocket's
  events (6, 7). Closing it needs either (A1) a generated hook in
  `_tw_main.py` that the Host calls on kill: delete the alarm and close the
  accepted WebSockets (an action, not a check: the gate stays in the
  platform; no `ctx.abort`), or (A2) accepting and documenting it (the
  node is gone either way, so such code can only act as the workload).

**B. Facet mode, one Dynamic Worker per object.** `Host_<Class>` as for
JS facets, with the Python modules as the Dynamic Worker's modules and the
app's Python main as its main module.
- Egress: the object's own node, no wrapper code (9).
- Kill: `ctx.facets.abort` (11), complete.
- About 25 to 40 MiB and 0.7 s cold start per object (12): an agent-per-user
  app with hundreds of objects would need GBs.
- No alarms (10), and the facet's env needs Python-usable platform proxies
  for every binding kind (KV, R2, D1 without the JS D1 wrapper, queues,
  services). Storage moves to `Host_<Class>`.

**C. Facet mode, one shared Dynamic Worker per class.** Like B, but one
Loader key per class.
- Egress: the workload node (12).
- Kill: `ctx.facets.abort`, complete (11). About 23 MiB once per class.
- Same alarm and env gaps as B. Storage moves to `Host_<Class>`.

**Creation from Python code (all options).** Python code holds raw
bindings, so reaching a new name of a node-backed class from Python is
refused `create_not_admitted` by the Host, as a raw JS binding is. Ways to
admit:
- (i) `tailworks.py` helper over a `TailnetApi` binding, for example
  `await tailnet(self.env).admit("Counter", name, request)`, which passes
  the request's ticket; hostd verifies it. The same binding gives Python
  `spawn`, `kill` and `self` (option 3 of the issue: `ctx.tailnet` as a
  binding, not wrapper code). Explicit, works for RPC too.
- (ii) the Host admits with `cf.tw.ticket` of a forwarded request (3).
  Implicit for `stub.fetch(request)`, nothing for RPC.
- (iii) no creation from Python code: objects are created only by
  `/_tw/o/<Class>/<name>` on the workload node (ticketed) and by
  `spawn`.
A Python object reaching another object can't attest its identity under A
(all objects share `tenant-py`'s props), so object-to-object creation
needs a ticket passed along too.

## Recommendation (not decided)

A with A1, plus (i), with `disable_ctx_exports` on `tenant-py`. It meets
the issue's acceptance (one node per object with tags, its own MagicDNS
name, kill refuses further calls with `killed`, create admission as for JS)
at no per-object cost, keeps the guards in platform code, and keeps
existing Python storage. Egress is attributed to the workload, as JS
plain-DO mode. B remains possible later for classes that need per-object
egress, at a documented per-object cost, once its env and alarm gaps are
closed.

## Decision

Open: see the question on #425.
