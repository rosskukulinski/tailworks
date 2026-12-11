# Create admission: how a new Durable Object gets made

Every named Durable Object in tailworks is a tailnet node. Creating one mints an
auth key and joins a device, so **creation is a platform decision**, never a
side effect of tenant code reaching a binding. This note is the design for
that decision (red-team Pass 3, findings RT3-06 and RT3-07 in
`security/RED-TEAM.md`; fix F4 in `security/LEDGER.md`). It replaces the
public-only guard of ADR-029 D5 with one rule for every path.

## The rule

hostd creates an object only when its creation was **admitted**:

| Who reaches a new name | What admits it |
|---|---|
| A **tailnet request** to the Worker (or `/_tw/o/<Class>/<name>` on the workload node) | the request's **create ticket**: hostd stamps `cf.tw.ticket` on every request it forwards from the tailnet; the runtime's guarded env presents it back (`admit`) |
| A **cron run** (`scheduled()`) | the run's ticket, stamped by hostd on the dispatch |
| An **object** (facet or plain DO) reaching another object through its env | the object's own identity (`as`, attested by the platform's props); chained creation is the app's logic |
| An object's **`ctx.tailnet.spawn()`** | the parent object (attested) |
| The Worker's `ctx.tailnet.spawn()` | the request's ticket |
| A **Workflow** (`run()` and its steps, ADR-040) | nothing for a class with its own node: it reaches existing objects only. An object of a class with no node (`"node": false`, which is also what a class missing from `tailnet.objects` gets) mints nothing, so no admission applies, and a Workflow reaches it as an `AgentWorkflow` reaches its Agent ([#359](https://github.com/rosskukulinski/tailworks/issues/359)) |
| `import { env } from "cloudflare:workers"` **while a ticketed tailnet request, cron run, queue batch or service binding call is being handled** | that invocation's ticket, until its handler settles ([below](#the-imported-env)) |
| A **public (Funnel) request** | only `public.create` on the class, under `maxObjects` and the per-tenant lane (ADR-029 D5) |
| Anything else: the imported `env` outside a ticketed invocation (module init, a public or ticket-less request, an alarm, a timer or `waitUntil` task still running after its handler settled), an `env` cached in a global from an earlier request, the platform binding `__TW` reached directly, a cached admit on a killed name | **nothing**: hostd answers `403 create_not_admitted` |

Existing objects are reachable by any of these paths. Bypassing the guard
therefore loses the ability to mint nodes rather than gaining it, which is
the inversion that closes RT3-06 and RT3-07.

A kill ends every admission for the name (#153). hostd drops the name's
pending admission and its `public.create` record, and `admit` answers
`410 killed` for the name until it is purged (`tw down --purge`), or
until its workload is undeployed and deployed again (#364): mgmt forgets
the workload's killed objects on that deploy, and the host forgets its
tombstones once the workload is no longer assigned to it. After that, a
caller has to admit the name again. A tenant purge drops all of
the tenant's admissions. The runtime's per-isolate admit cache keeps only
"this object exists" answers, for 60 seconds, and a plain DO's kill evicts
its entry.

## The ticket

`v1.<expiry unix ms>.<trace id>.<hex HMAC-SHA256>` under the instance root
key (`MAC_KEY`, the same per-instance key that signs egress MACs). hostd
issues it (`hostd/gen.CreateTicket`) when it forwards a tailnet request or
dispatches a cron run, and verifies it (`VerifyTicket`) on `admit` and on a
Worker-level `spawn`. It never leaves the host. Validity is `TicketTTL`,
two minutes: a request's lifetime plus slack.

Tenant code can read the ticket (it is in `request.cf`, like everything
else about the request) and could save it in a global. What it buys is
bounded: for two minutes after a tailnet request, a public request handled
by the same isolate could create through the saved ticket, one name per
`admit`. The docs already name "an env saved in a global" as app-side
responsibility; this is the same residual, now with a clock on it.

## The imported env

Cloudflare's docs and the Agents SDK examples reach bindings through
`import { env } from "cloudflare:workers"` rather than the handler's `env`
argument ([#355](https://github.com/rosskukulinski/tailworks/issues/355)).
workerd's imported `env` is a view of the current async context's env,
which `withEnv(newEnv, fn)` replaces for `fn` and everything it schedules.
The runtime uses that: a ticketed invocation's handler runs in a **ticket
scope**, inside `withEnv`, where the imported `env` is guarded like the
handler's own. Its namespaces read the ticket when they are called, from
the scope the call runs in (an `AsyncLocalStorage`), not from the scope
they were read in. So the authority of the imported `env` is exactly the
authority of the request being handled:

- **The calling invocation's ticket.** Libraries cache what they read
  from the imported `env` (the Agents SDK keys its namespace map by the
  env object, which for the imported `env` is one object for the isolate's
  life). A namespace cached during one request and called during another
  admits with the second request's ticket. Two concurrent requests never
  see each other's ticket, and a call from a request with no ticket, or
  from a public request, admits nothing.
- **Until the handler settles.** A timer or `waitUntil` task the handler
  left behind still runs in its scope, but once the handler has returned
  (or thrown) the scope admits nothing: the call reaches existing objects
  as a raw binding does, and a new name is `create_not_admitted`. The
  handler's own `env` argument is not cut off this way: it carries its
  ticket for the ticket's two minutes ([the ticket](#the-ticket)).
- **Not outside one.** At module init, in an alarm or in a Durable
  Object's own code there is no scope, so the imported `env` (or anything
  cached from it) admits nothing. Objects create through their own
  `this.env`, attested `as` themselves.

Inside the scope `__TW` is absent from the imported `env`, as from the
handler's.

## Where the pieces live

- **hostd** (`hostd/http.go`, `hostd/public.go`, `hostd/objects.go`):
  `ingressHandler` and `invokeCron` stamp the ticket; the `admit` op
  records an admission for an attested `as` or a valid ticket, else applies
  the public rules; `ensure` refuses to create a name with no admission
  (`needsAdmission`, `takeAdmissionLocked`); `spawn` from the workload
  needs the ticket; `ready` never creates. Admissions live in memory for
  `TicketTTL` and are consumed by the create.
- **Platform worker** (`hostd/gen/js/platform.js`): the Host DO awaits
  hostd's `ensure` before any tenant code runs, for `fetch` and for RPC,
  and no longer reads `request.cf` to decide whether a request is public
  (that was RT3-06: tenant code controls `cf` in-process). `TailnetApi`
  passes the ticket on `admit` and strips `actingFor`/`public` from tenant
  args. `/_tw/o/<Class>/<name>` admits with the request's ticket. Cron
  runs are dispatched to the tenant service as a fetch carrying
  `cf.tw{kind: scheduled, cron, scheduledTime, ticket}`; the runtime
  wrapper turns it into a `scheduled(controller, env, ctx)` call. (workerd's
  native `Fetcher.scheduled()` builds its own controller, so a ticket could
  not ride on it.)
- **Imported env** (`js/packages/tailnet/src/importedenv.ts`,
  `hostd/gen/importedenv.go`): the tenant main module hands workerd's
  `withEnv` to the runtime, and the wrapper runs each ticketed handler in
  a scope as described [above](#the-imported-env).
- **Runtime** (`js/packages/tailnet/src/runtime.ts`, embedded as
  `hostd/gen/js/tw-rt.js`): every env handed to tenant code is a
  **guarded env**: `__TW` removed, each DO namespace wrapped so that a
  name is admitted before any call reaches it (with the ticket for a
  request, with `as` for an object). Public requests keep the stricter
  guard (no `newUniqueId`, no `get(id)` without a name, no spawn/kill). A
  plain DO whose creation was refused answers `create_not_admitted` from
  `fetch`.
- **`principal`** on `spawn` is now only `"inherit"` (default) or `"none"`;
  a name there is ignored (RT3-08 b).

## Compatibility

- `import { env } from "cloudflare:workers"` creates node-backed objects
  while a ticketed request is being handled, so the Agents SDK examples
  that pass it to `routeAgentRequest` / `getAgentByName` run unmodified.
  Outside that, it and an env cached in a module global still work for
  **existing** objects and for `node: false` classes, but can't **create**
  node-backed objects.
- Inside a facet, `env.X.getByName(n)` keeps working with promise
  pipelining for RPC methods; the guard settles the stub before `fetch()`
  (which never pipelined).
- The `mcp` template's `ENV = env` cache is unaffected (`TwBudget` is
  `node: false`), but it is the pattern to avoid.
- The hostd API op `ready` used to create the object if it was missing; it
  now answers `unknown_object`. `spawn` always precedes it.

## Tests

- `hostd/gen` `TestCreateTicket`; `TestGeneratedWrapperPublic`
  (`HostDORechecksWithHostd`, `TailnetAdmitsWithTicket`);
  `TestGeneratedWrapperProbe`, `TestGeneratedCron` on the fetch-dispatched
  scheduled path.
- `hostd` `TestPublicIngress` §3b: the raw binding, its RPC path, a direct
  `__TW.call("spawn")` and a cached env from a tailnet request all fail
  closed from the internet and from the tailnet; the guarded env creates;
  existing objects stay reachable.
- `js/packages/tailnet/test/public.test.js`: ticketed admits, `__TW`
  absent, a ticket-less tailnet request cannot admit a new name.
- `js/packages/tailnet/test/importedenv.test.js` and `hostd/gen`
  `TestImportedEnvAdmission` (real workerd): the imported env creates with
  the request's ticket; outside a request, after the handler settled, on a
  public or ticket-less request and across concurrent requests it admits
  nothing.
