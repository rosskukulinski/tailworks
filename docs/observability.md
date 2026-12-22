# Logs, metrics and traces

tailworks records every request to your workloads and Durable Objects, keeps
metrics for them and for itself, and traces requests across tailnet hops.
It is built on open formats: Prometheus for scraping, and OpenTelemetry
(OTLP) for exporting logs, metrics and traces to a collector you run.

Nothing needs configuring for the first two:

- `tw logs <workload>` shows one structured line per request.
- Every host and mgmt serve `GET /metrics` on their own tailnet node.

Export to a collector is one command: `tw telemetry set`. The design is
[ADR-045](design/adr/045-observability.md).

No collector yet? [`deploy/observability/`](../deploy/observability/README.md)
is one: a tailnet-only OpenTelemetry Collector, Prometheus, Loki, Tempo and
Grafana in one `docker compose up`, with dashboards for workloads and for
the platform, and alert rules. `deploy/observability/sandbox.sh up` tries it
against a throwaway tailnet. [Dashboards](#dashboards) shows them and how to
use them in a Grafana you already run.

## Request logs: `tw logs`

```console
$ tw logs support
2026-11-15T10:00:00.123Z GET /agents/support-agent/alice 200 14ms  SupportAgent/alice  caller=alice@example.com  trace=4bf92f3577b34da6a3ce929d0e0e4736
    log   loaded 3 messages
2026-11-15T10:00:02.511Z POST /hook 500 3.2ms exception  caller=public:203.0.113.9  trace=9a1c…
    error TypeError: Cannot read properties of undefined (reading 'id')
          at Object.fetch (src/index.ts:41:18)
2026-11-15T10:00:02.530Z fetch GET /alice ok  SupportAgent  trace=4bf92f35…
    warn  cache miss
```

Each record is one request through tailworks' ingress (`kind: request`), or one
invocation that had none (`kind: invocation`: a Durable Object called from
your Worker, an alarm, a cron run, an RPC call). A record holds:

- the time, tenant, workload and deployment;
- the object (tailworks object ID, class and name);
- the **verified caller**: the tailnet node, the user for a person's
  device, its tags, or `public` and the client IP for a Funnel request;
- the method, path, status and duration;
- the invocation's outcome (`ok`, `exception`, `canceled`, …);
- its `console.*` lines (with their level) and uncaught exceptions;
- the W3C trace and span IDs, and the audit trace ID (`tw audit --trace`).

Flags:

| Flag | |
|---|---|
| `-n 50` | the last 50 records (that match the filters) |
| `-f` | follow |
| `--json` | the records as JSON Lines (the `RequestRecord` schema in [api/openapi.yaml](../api/openapi.yaml)) |
| `--object <id \| Class/name \| Class \| name>` | one object, or one class |
| `--status 404`, `--status 5xx` | a status or a class of statuses |
| `--outcome exception` | a workerd outcome |
| `--errors` | status ≥ 400, an outcome other than `ok`, or an exception |
| `--caller <text>` | callers whose login or node name contains it (`public` for Funnel) |
| `--trace <id>` | one trace (a prefix works), or an audit trace ID |
| `--console` | the app's raw output instead: workerd's stdout, the node runtime's `app.log`, a microVM's console |

The filters run on the host, so `tw logs api --errors -n 20` is the last 20
errors, not the errors among the last 20 records. From a `tw link`ed
machine `tw logs` works the same (mgmt reads the host holding the
workload's lease).

A record never contains request or response bodies, query strings, request
headers, secret values or create tickets.

A request and its workerd invocation are reported separately and joined on
the host; a record is written when both halves are in, or 2 s after the
first. A Durable Object invocation with no ingress half (called from your
Worker) appears about 2 s after it ran.

The records are in `~/.tailworks/hostd/tenants/<tenant>/logs/<workload>.requests.jsonl`
on the host.

## Metrics: `GET /metrics`

hostd and mgmt serve the Prometheus text format on **port 9464 of their own
tailnet node**, and on their local operator sockets (hostd's run-dir socket;
mgmt's `-local-dev` unix socket, host token required), nowhere else. There
is no token on the port: the tailnet policy decides who can scrape. Grant
your Prometheus (here tagged `tag:prometheus`) the port:

```jsonc
"grants": [
  {"src": ["tag:prometheus"], "dst": ["tag:tw-host", "tag:tw-mgmt"], "ip": ["tcp:9464"]},
],
```

Then scrape the nodes by MagicDNS name:

```yaml
scrape_configs:
  - job_name: tw
    static_configs:
      - targets: ["tw-mgmt.<tailnet>.ts.net:9464", "<host-id>.<tailnet>.ts.net:9464"]
```

`tw up` runs mgmt and the host in one process with one node, `tw-mgmt`,
which serves both sets of metrics. `-metrics-port` on `tw-hostd` and
`tw-mgmt` changes the port (`0` turns it off).

These are operator metrics: they cover every tenant on the host. A tenant
gets its own workloads' metrics through its OTLP export (below).

Names follow the OpenTelemetry semantic conventions where one exists, and
the standard OpenTelemetry → Prometheus translation (dots become `_`, the
unit becomes a suffix, counters end in `_total`).

### hostd

| OpenTelemetry name | Prometheus name | Type | Attributes | What |
|---|---|---|---|---|
| `http.server.request.duration` (s) | `http_server_request_duration_seconds` | histogram | `http.request.method`, `http.response.status_code`, `tw.tenant.id`, `tw.workload`, `tw.object.class` | every request to a workload or object, any tier, through hostd's ingress (requests, errors and latency) |
| `http.client.request.duration` (s) | `http_client_request_duration_seconds` | histogram | `http.request.method`, `http.response.status_code`, `error.type` (a refusal: `peer_not_visible`, `forbidden_destination`, …), `tw.tenant.id`, `tw.workload`, `tw.object.id` | egress, **per object** |
| `tw.invocations` | `tw_invocations_total` | counter | `tw.tenant.id`, `tw.workload`, `tw.object.class`, `tw.invocation.event` (`fetch`, `alarm`, `rpc`, `scheduled`, …), `tw.invocation.outcome` | workerd invocations (from its tail) |
| `tw.do.wakeups` | `tw_do_wakeups_total` | counter | `tw.tenant.id`, `tw.workload`, `tw.object.class` | Durable Object instances started in workerd |
| `tw.do.objects` | `tw_do_objects` | gauge | `tw.tenant.id`, `tw.workload`, `tw.object.class` (empty for workload nodes), `tw.object.status` | objects on this host by status (`ready`, `pending`, `killed`, …) |
| `tw.workloads` | `tw_workloads` | gauge | `tw.tenant.id`, `tw.workload.status` | workloads on this host by status |
| `tw.host.capacity` | `tw_host_capacity` | gauge | `tw.resource` (`nodes`, `vms`, `vm_memory_mib`, `huge_memory_mib`, `vcpus`, `scratch_mib`) | the host's capacity vector |
| `tw.host.usage` | `tw_host_usage` | gauge | `tw.resource` (the same, plus `containers`) | live usage against it |
| `tw.host.panics` | `tw_host_panics_total` | counter | `tw.tenant.id`, `tw.workload`, `tw.role` (`ingress`, `host-api`, `egress`, `egress-tunnel`, `container-exec`, `supervisor`, `telemetry`, `cron`, `queue`, `path-probe`) | panics recovered at a goroutine root that serves one tenant: that goroutine ended, the host kept serving; the host's log has the stack (one line per panic, `role`, `tenant`, `workload`). A panic anywhere else still exits the process, which the service manager restarts |
| `tw.logs.dropped` | `tw_logs_dropped_total` | counter | `tw.tenant.id`, `tw.workload` | request records not written: over the workload's rate (below), or one hostd could not encode (a bug; said once in its log) |
| `tw.public.rejected` | `tw_public_rejected_total` | counter | `tw.tenant.id`, `tw.workload`, `tw.public.reason` (`conns`, `ip_conns`, `rate_limited`, `too_large`) | public requests and connections the public listener's limits refused (added once a minute, with the `public_rejected` audit summary) |
| `tw.telemetry.export.dropped` | `tw_telemetry_export_dropped_total` | counter | `tw.tenant.id`, `tw.workload`, `tw.signal` | telemetry not exported (queue full, or the export failed) |
| `tw.telemetry.export.errors` | `tw_telemetry_export_errors_total` | counter | `tw.tenant.id`, `tw.workload`, `tw.signal` | failed OTLP exports |
| `tw.platform.host.heartbeat_age` (s) | `tw_platform_host_heartbeat_age_seconds` | gauge | | seconds since the last heartbeat mgmt answered, counted from when it was sent (since the host started while none has); the host fences its stateful workloads past `FenceAfter` (30 s) |
| `tw.platform.host.fenced` | `tw_platform_host_fenced` | gauge | | `1` while the host has fenced its stateful workloads for want of a heartbeat (ADR-028 §3), else `0` |
| `tw.platform.host.restarts` | `tw_platform_host_restarts_total` | counter | `tw.tenant.id`, `tw.workload`, `tw.process` (`workerd`, `node`) | workload processes restarted after exiting on their own (a crash loop counts every exit) |
| `tw.platform.host.audit_pending` | `tw_platform_host_audit_pending` | gauge | | chained audit records waiting to reach mgmt (in memory and spilled to disk) |
| `tw.platform.host.egress_refused` | `tw_platform_host_egress_refused_total` | counter | `tw.tenant.id`, `tw.workload`, `tw.error.code` | egress flows refused (`tcp_egress_unavailable`, `internet_flow_limit`, `peer_not_visible`, …), every one: a refused flood of `internet_flow_limit` is one audit record per episode but counts here in full |

### mgmt

| OpenTelemetry name | Prometheus name | Type | Attributes | What |
|---|---|---|---|---|
| `tw.mint.duration` (s) | `tw_mint_duration_seconds` | histogram | `tw.tenant.id`, `tw.mint.pooled` | an object's node mint, create to minted |
| `tw.mint.stage.duration` (s) | `tw_mint_stage_duration_seconds` | histogram | `tw.mint.stage` (`queued`, `load`, `claim`, `throttle`, `reclaim`, `broker`, `createkey`, `custody`, `commit`) | one stage of a mint attempt (the "mint spans" log line) |
| `tw.platform.heartbeats` | `tw_platform_heartbeats_total` | counter | `tw.heartbeat.outcome` (`ok`, `error`) | host heartbeats (`PUT /v1/hosts/{id}/status`); its rate is heartbeats per second |
| `tw.platform.heartbeat.duration` (s) | `tw_platform_heartbeat_duration_seconds` | histogram | | one heartbeat, arrival to answer, with all its store statements (p99 from the buckets) |
| `tw.platform.lease.renew_failures` | `tw_platform_lease_renew_failures_total` | counter | | namespace leases a heartbeat could not renew (the host is told to revoke them) |
| `tw.platform.assignments.lists` | `tw_platform_assignments_lists_total` | counter | | assignment listings by hosts (`GET /v1/hosts/{id}/assignments`): a host lists when its heartbeat's `assignmentsVersion` changed, every 10 heartbeats otherwise, so a rate near the heartbeat rate means churn (or hosts from before 0.8 polling every tick) |
| `tw.platform.assignments.list.duration` (s) | `tw_platform_assignments_list_duration_seconds` | histogram | | one assignment listing, arrival to answer |
| `tw.platform.store.op.duration` (s) | `tw_platform_store_op_duration_seconds` | histogram | `tw.store.op` (`select`, `insert`, `update`, `delete`, `begin`, `commit`, `rollback`, `ping`, `prepare`, `connect`, …), `tw.store.table` (absent when the op has none, or the statement starts with a subquery) | one store statement at the SQL driver, SQLite or Postgres |
| `tw.platform.store.errors` | `tw_platform_store_errors_total` | counter | `tw.store.op`, `tw.store.table` | store statements the driver failed (connection lost, `SQLITE_BUSY`, a constraint, a cancelled context) |
| `tw.platform.hosts` | `tw_platform_hosts` | gauge | `tw.host.status` (`live`, `stale`, `pending`) | registered hosts by status, as `tw host ls` shows them (read at the scrape; one row per host) |
| `tw.platform.hosts.skewed` | `tw_platform_hosts_skewed` | gauge | | registered hosts outside the version window (`tw status`'s `versions.skewed`, [ADR-041 §7](design/adr/041-upgrades-and-releases.md)): placement skips them until they are upgraded (read at the scrape, as the hosts above) |
| `tw.platform.objects` | `tw_platform_objects` | gauge | `tw.object.status` (`pending`, `minted`, `assigned`, `ready`) | live objects by status, counted on every reaper tick (every 10 s, on each replica); absent until the first tick |
| `tw.platform.objects` | `tw_platform_objects` | gauge | `tw.object.status` (`pending`, `minted`, `assigned`, `ready`) | live objects by status, from the reaper's last pass (every 10 s); absent until the first pass |
| `tw.platform.mint.unknown` | `tw_platform_mint_unknown_total` | counter | `tw.mint.resolution` (`kept`, `undone`, `unresolved`) | mint commits whose outcome the store could not tell within the mint's budget (the store was that slow), by how the later reconcile settled them: the commit had landed (`kept`), it had not and the attempt's key and custody entry were deleted (`undone`), or the store stayed unreadable for about two minutes (`unresolved`, logged at error; the key expires at the API within 5 min) |
| `tw.platform.reaper.kills` | `tw_platform_reaper_kills_total` | counter | `tw.kill.reason` (`ttl_expired`, `parent_dead`, `pool_unjoined`) | objects the reaper killed (a cascade counts every object) |
| `tw.platform.device_deletes.pending` | `tw_platform_device_deletes_pending` | gauge | | killed objects whose tailnet device this replica still has to delete |
| `tw.platform.audit.appended` | `tw_platform_audit_appended_total` | counter | | audit records this replica appended to the hash chain |
| `tw.platform.audit.outbox` | `tw_platform_audit_outbox` | gauge | | audit intents older than the drain delay (3 s) that the last outbox drain found; above `0` for long, state changes' records are not reaching the chain |
| `tw.platform.audit.drain_failures` | `tw_platform_audit_drain_failures_total` | counter | | appends from the outbox to the chain that failed (the intent is kept and retried) |
| `tw.platform.audit.chain_ok` | `tw_platform_audit_chain_ok` | gauge | `tw.audit.chain` (`mgmt`, `host:<id>`) | `1` while the last verification of the chain on this replica passed, `0` when it found a modified, removed or reordered record (`brokenAt`) or could not read the chain; absent until the chain is verified. A host's chain is verified every time the host sends records (`POST /v1/audit`); the `mgmt` chain when asked (`tw audit`, `GET /v1/audit/verification`, the console's audit page) |
| `tw.platform.clock.offset` (s) | `tw_platform_clock_offset_seconds` | gauge | | store clock minus this replica's wall clock at the last sync (`0` with SQLite: the local clock is the store clock) |
| `tw.platform.clock.sync_age` (s) | `tw_platform_clock_sync_age_seconds` | gauge | | seconds since the store clock was last sampled (`0` with SQLite) |
| `tw.platform.clock.ok` | `tw_platform_clock_ok` | gauge | | `1` while the offset is within 2 s and the last sample within 30 s (`tw status`'s clock check), else `0` |
| `tw.platform.replicas.live` | `tw_platform_replicas_live` | gauge | | tw-mgmt replicas seen on this store in the last 30 s, this one included |
| `tw.platform.replicas.ok` | `tw_platform_replicas_ok` | gauge | | `1` while the live replicas agree on custody and versions, else `0` |
| `tw.platform.api.errors` | `tw_platform_api_errors_total` | counter | `http.response.status_code`, `tw.error.code` ([errors.md](errors.md)) | error responses of the mgmt API on every listener; `version_skew` is a host or replica refused for its version. `no_cert` (a host's certificate lookup of a caller that isn't an object) is an expected answer and not counted |

The `tw.platform.*` metrics are the platform's own health, on both
components: they answer "is tailworks working" where the others answer
"what are the tenants doing". Their names suit alert rules: counters end
in `_total`, durations in `_seconds`, and a condition is a `0`/`1` gauge.
None adds load: the gauges that need the store read one small table at the
scrape or are sampled from a loop mgmt runs anyway. A host's workloads and
objects by status are `tw.workloads` and `tw.do.objects` above.

Each metric keeps at most 2000 series; more fold into one series with the
attribute `otel_metric_overflow="true"`, so per-object attributes can't grow
a host's memory without bound.

CPU time isn't reported: workerd measures it only on Cloudflare's edge (its
tail events carry `cpuTime: 0`). Wall time is the request's duration at
hostd's ingress.

## Export to a collector: `tw telemetry set`

```sh
tw telemetry set --otlp http://otel-collector:4318 --header authorization
# Enter a secret value for header authorization: ********
tw telemetry          # show (header names only)
tw telemetry rm       # stop
```

Every workload of the tenant then exports, with OTLP/HTTP and the JSON
encoding, to `<endpoint>/v1/logs`, `/v1/metrics` and `/v1/traces`:

- **logs**: one log record per request (`event.name` `tw.request` or
  `tw.invocation`), one per `console.*` line and one per exception, all
  with the request's trace and span IDs;
- **metrics**: the workload's series of the hostd metrics above, every
  30 s (cumulative);
- **traces**: the spans below.

The resource is `service.name` = the workload, `service.namespace` = the
tenant ID, `service.instance.id` = `<host>/<workload>`, plus `host.name`,
`tw.tenant.id` and `tw.workload`.

**The collector is reached over the tailnet, from each workload's own
node.** It must be a tailnet peer that the policy lets the workload reach,
for example:

```jsonc
"grants": [
  {"src": ["tag:tw-wl-support"], "dst": ["tag:otel"], "ip": ["tcp:4318"]},
],
```

A collector on the public internet is refused, like any other egress. An
OpenTelemetry Collector with the default OTLP receiver works as is:

```yaml
receivers:
  otlp:
    protocols:
      http:
        endpoint: 0.0.0.0:4318
```

`--signals logs,traces` exports only some signals. Header values
(collector credentials) are stored encrypted in mgmt's custody like
[secrets](secrets.md); no command or API returns them, and they are never
logged or audited. `--header NAME=VALUE` is for values that aren't secret
(`x-scope-orgid=acme`). Hosts pick up a change within a minute.

## Traces

tailworks propagates the W3C `traceparent` header across every hop:

```
caller ──▶ hostd ingress ─────────▶ Worker ──stub.fetch()──▶ Durable Object ──fetch()──▶ hostd egress ──▶ next tailnet hop
           SERVER span                       CLIENT span "<Class> fetch"                  CLIENT span
           (parent: the caller's)            (parent: ingress)                            (parent: the DO's context)
```

- A tailnet caller's `traceparent` is honoured. A public (Funnel) request
  always starts a new trace.
- With no incoming `traceparent`, the trace ID is the request's audit trace
  ID, so `tw audit --trace <id>` finds the same request.
- Inside workerd, egress `fetch()` and a Durable Object stub's `fetch()`
  carry the running handler's context. If your code sets its own
  `traceparent` on a request, tailworks keeps it.
- Every span carries the object (`tw.object.id`, class and name), and the
  ingress span the verified caller and `tw.audit.trace_id`: each object is
  its own tailnet node, so a trace shows which object called which.
- Trace context is observability data. It never decides authorization,
  and the audit trail's trace IDs are always tailworks' own.

Invocations that have no request headers get their trace from the runtime
or from hostd:

- **RPC to a Durable Object** (`stub.method(...)`, through an `env`
  binding) gets a CLIENT span `<Class> <method>` in the caller and a
  SERVER span `<Class> <method>` in the object, its child. The runtime
  carries the context as one extra trailing argument, and the object's
  wrapper removes it before your method runs, so your method gets exactly
  the arguments the caller passed. The object's invocation record carries
  the SERVER span's trace and span IDs.
- **An alarm** starts a new trace: a root SERVER span `<Class> alarm`. The
  alarm's record carries it.
- **A cron run** starts a new trace too. hostd opens the root SERVER span
  `scheduled <workload>` (its trace ID is the run's audit trace ID), and
  `scheduled()` runs inside it, so the run's record has the same trace.
- Egress, `ctx.tailnet.fetch()`, stub `fetch()` and RPC made inside any of
  these join that trace, as they do inside a request. `ctx.tailnet.fetch()`
  uses the same propagating `fetch()`, so it always joins the caller's trace,
  and hostd's egress span is the hop's CLIENT span.
- workerd's tail event for an RPC call or an alarm has no headers, so it
  can't carry a `traceparent`. hostd matches the record to the runtime's
  SERVER span by object, by event (the alarm, or the RPC method) and by
  start time (within 2 s). Two calls to the same method of the same
  object that start within that window may get each other's trace IDs. A
  record whose span never arrives is written after the join wait, with no
  trace.

Not traced yet:

- RPC through a raw binding (one that skips tailworks' guarded `env`, such
  as `import { env } from "cloudflare:workers"`), RPC to a Worker's own
  entrypoints or a service binding, and RPC made while no handler's trace
  is running (for example from a WebSocket event). The callee runs with no
  trace.
- WebSocket events (`webSocketMessage`, `webSocketClose`), queue consumer
  batches, Workflow steps, and storage operations. Their records have no
  trace.

## Dashboards

Two example Grafana dashboards are in
[`deploy/observability/grafana/dashboards/`](../deploy/observability/grafana/dashboards/):

**tailworks · Workloads** (`tailworks-workloads.json`) is for the people who
run apps: requests, errors and latency per workload, Durable Object
invocations and wakeups, egress and its refusals, and the request records,
`console.*` lines and traces of the selected workloads. A log line's trace
ID opens the trace, and a trace links back to its logs.

![tailworks · Workloads](assets/observability/workloads.png)

![tailworks · Workloads: logs and traces](assets/observability/workloads-logs.png)

**tailworks · Platform** (`tailworks-platform.json`) is for operators: is
tailworks itself working? It shows scrape targets, live, stale and fenced
hosts, the store clock, mgmt replica agreement, heartbeats, lease
renewals, API errors, the reaper, mints by stage, store statements and the
audit backlog.

![tailworks · Platform](assets/observability/platform.png)

[`deploy/observability/alerts.yaml`](../deploy/observability/alerts.yaml)
has Prometheus alert rules for the platform events that need a person: a
scrape target down, a stale or fenced host, hosts outside the version
window, clock skew, mgmt replicas that disagree, failed lease renewals, a
broken audit chain, a stuck audit backlog, a crash loop or frequent
restarts, and dropped telemetry. [Alert rules](#alert-rules) below has one
row per rule.

### With the bundled stack

[`deploy/observability/`](../deploy/observability/README.md) provisions
both dashboards and the alert rules. To try it without a tailnet (from a
checkout, with Docker):

```sh
make deps build
deploy/observability/sandbox.sh up      # Headscale, tw up, the stack, a demo app, load
open http://127.0.0.1:3000
deploy/observability/sandbox.sh down
```

On your tailnet:

1. Add the policy for the stack's node, `tag:otel`: it reaches
   `tcp:9464` on `tag:tw-mgmt` and `tag:tw-host`, your workloads' and
   objects' tags reach it on `tcp:4318`, and people reach Grafana on
   `tcp:3000`. The [README](../deploy/observability/README.md#1-the-tailnet-policy)
   has the snippet.
2. `cp .env.example .env`, set `TS_AUTHKEY` (a key for `tag:otel`) and
   `GF_ADMIN_PASSWORD`, then `docker compose up -d --wait` in
   `deploy/observability/`.
3. List the nodes to scrape in `targets/tailworks.yaml` (`tw-mgmt:9464`
   for `tw up`; add each separate host).
4. `tw telemetry set --otlp http://otel:4318` for each tenant.
5. Open `http://otel:3000`.

### In your own Grafana

Import each JSON file (**Dashboards → New → Import**) and pick your
Prometheus, Loki and Tempo in the variables at the top: the dashboards
name no data source of their own. They expect the data to look the way
the bundled stack stores it:

- **Prometheus scrapes `/metrics` with `job_name: tailworks`.** The
  Platform dashboard and the Workloads dashboard's *scrape* source select
  `job="tailworks"`:

  ```yaml
  scrape_configs:
    - job_name: tailworks
      static_configs:
        - targets: ["tw-mgmt.<tailnet>.ts.net:9464", "<host-id>.<tailnet>.ts.net:9464"]
  ```

- **OTLP metrics reach Prometheus with the standard name translation**
  (`http_server_request_duration_seconds`, `tw_invocations_total`: what
  Prometheus 3's OTLP receiver and the Collector's Prometheus exporters
  produce by default), with the tenant and workload as labels. With
  Prometheus's own OTLP receiver
  (`--web.enable-otlp-receiver`):

  ```yaml
  otlp:
    promote_resource_attributes: [service.name, service.namespace, tw.tenant.id, tw.workload]
  ```

  The Workloads dashboard's *OTLP export* source is every job other than
  `tailworks`.
- **Logs reach Loki over OTLP** (Loki 3's `/otlp` endpoint), so
  `service_name` (the workload) and `service_namespace` (the tenant) are
  stream labels and the record's attributes (`event_name`, `trace_id`,
  `http_response_status_code`, …) are structured metadata. For the log →
  trace link, give the Loki data source a derived field on the `trace_id`
  label that opens Tempo.
- **Traces reach Tempo** with TraceQL search on.

For the alert rules, add `alerts.yaml` to Prometheus's `rule_files`. To
provision the dashboards rather than import them, point a Grafana
dashboard provider at the directory (the stack's is
`deploy/observability/grafana/provisioning/tailworks.yaml`).

### Alert rules

[`deploy/observability/alerts.yaml`](../deploy/observability/alerts.yaml)
is one rule per platform event that needs a person, over the
`tw.platform.*` metrics above. The bundled stack loads it; in your own
Prometheus, add it to `rule_files` and point Prometheus at an Alertmanager
(or recreate the rules as Grafana-managed rules with a contact point) to
be paged. Each threshold follows a timing constant of the platform
([ADR-028 "Timing relations"](design/adr/028-database-lease-clock-hosts-fence-themselves.md),
[limits.md](limits.md)), named in the table, so a constant that moves has
its rule to move with it; a test keeps every expression on metrics the
registries export and this table complete. `critical` means tenants are
affected or the evidence is in doubt, `warning` that something needs a
person soon, `info` that an app's owner should know. Everything here is
also visible by polling: `tw status`, `tw host ls`, `tw ls` and `tw audit`.

| Alert | Means | Expression | Threshold, and why | What to do |
|---|---|---|---|---|
| `TailworksTargetDown` (critical) | a host or mgmt doesn't answer `/metrics` | `up{job="tailworks"} == 0` for 2 m | four scrapes at the stack's 30 s `scrape_interval`; a `tw upgrade` restart is shorter | the node is down, or the tailnet policy no longer lets the scraper reach `tcp:9464` |
| `TailworksHostStale` (critical) | a registered host has stopped heartbeating | `max(tw_platform_hosts{tw_host_status="stale"}) > 0` for 1 m | a host is stale after `HostLeaseTTL` (10 s) without a heartbeat (at least three, so one lost doesn't flap it); 1 m is past `NamespaceLeaseTTL` (45 s), so when it fires the host's leases have expired and its stateful workloads, fenced since `DefaultFenceAfter` (30 s), can be moved. `max`, not `sum`: every mgmt replica reports the same table | `tw host ls` names it; the `tw-hostd` log on the host says why. A replicated workload fails over on its own; another needs `tw deploy --force-takeover` ([hosts.md](hosts.md)) |
| `TailworksHostFenced` (critical) | a host has stopped its stateful workloads for want of a heartbeat | `tw_platform_host_fenced == 1` for 1 m | the host fences at `DefaultFenceAfter` (30 s) after its last answered heartbeat left (ADR-028 §3); 1 m is past `NamespaceLeaseTTL`, so the fence has outlived the host's leases and mgmt may move the workloads | the host can't reach mgmt: mgmt, the store or the tailnet between them is down. Stateless workloads keep serving; the fence lifts by itself on the next answered heartbeat |
| `TailworksVersionSkew` (warning) | hosts outside mgmt's version window | `max(tw_platform_hosts_skewed) > 0 or sum(increase(tw_platform_api_errors_total{tw_error_code="version_skew"}[10m])) > 0` | the window is a release-line rule ([ADR-041 §7](design/adr/041-upgrades-and-releases.md): N−1 ≤ host ≤ N), not a timing one, and an orderly upgrade (mgmt first, then the hosts) never leaves it, so there is no transient to wait out; the counter keeps a refused registration visible for 10 m | `tw status` lists the registered hosts placement skips (`versions.skewed`); a host refused at registration (newer than mgmt, or more than one line behind) can't join at all. Upgrade mgmt first, then the hosts ([upgrading.md](upgrading.md)) |
| `TailworksClockSkew` (warning) | a mgmt replica's clock disagrees with the store clock, or hasn't sampled it | `tw_platform_clock_ok == 0` for 1 m | the gauge is `tw status`'s check: offset within `MaxClockOffset` (2 s), a sample within `MaxClockSyncAge` (30 s), sampled every `dbClockSyncEvery` (5 s); 1 m is two stale windows, so a store that answers again inside one (a Postgres failover) resolves before it pages, and a real offset, which is steady, does | `tw status` shows the offset and the sync age. Lease and expiry decisions use the store clock, so nothing is unsafe meanwhile; fix NTP on the replica, or the store's reachability |
| `TailworksReplicasDisagree` (warning) | live mgmt replicas disagree on custody or version | `tw_platform_replicas_ok == 0` for 5 m | a stopped replica leaves the live count after `ReplicaLiveTTL` (30 s), so a rolling upgrade disagrees for the roll's length; 5 m (10 × `ReplicaLiveTTL`) outlasts one | `tw status` lists the replicas and their versions: finish the roll, or stop the replica that doesn't belong |
| `TailworksLeaseRenewFailures` (warning) | heartbeats tried to renew namespace leases the hosts no longer hold | `increase(tw_platform_lease_renew_failures_total[5m]) > 0` | a lease is lost when its host missed heartbeats for `NamespaceLeaseTTL` (45 s), when the workload moved, or when the store failed the renewal; the event is instantaneous, so the 5 m window is what keeps it visible | mgmt told the hosts to revoke them, so the workloads on them stopped. One at a move or undeploy is the heartbeat racing the release; a stream means hosts are losing heartbeats (the two alerts above) or the store is failing (`tw_platform_store_errors_total`) |
| `TailworksAuditChainBroken` (critical) | an audit chain failed its last verification | `tw_platform_audit_chain_ok == 0` | a verdict, not a rate, so no threshold. A host's chain is verified every time the host sends records; the `mgmt` chain when asked (`tw audit`, `GET /v1/audit/verification`, the console), so have something ask on a schedule if nobody looks | `tw audit` reports `BROKEN at <seq>` (`GET /v1/audit/verification` covers every chain): the records before it are intact, nothing after it is trustworthy. Compare with a backup; treat the store as tampered with until explained ([security-model.md](security-model.md)) |
| `TailworksAuditBacklog` (warning) | audit records aren't reaching the chain | `tw_platform_audit_outbox > 0 or tw_platform_host_audit_pending > 1000` for 10 m | the outbox gauge is sampled every reaper tick (`DefaultReapInterval`, 10 s) and counts intents older than the 3 s drain delay that the request path left behind, so a store blip reads above `0` once and 10 m means appends keep failing; on a host, one `auditFlushBatch` (1000) is what a heartbeat can send, so more than that waiting for 10 m means `POST /v1/audit` fails or can't keep up (at `maxPendingAudit`, 10 000, records spill to disk and tenant notes are refused) | on mgmt, `tw_platform_audit_drain_failures_total` says why the outbox doesn't drain (usually the store); on a host, mgmt is refusing or not answering `POST /v1/audit` (the hostd log says which) |
| `TailworksCrashLoop` (warning) | a workload's process exits as soon as it starts | `max_over_time(tw_workloads{tw_workload_status="crashloop"}[5m]) > 0` | hostd's own verdict: two exits in a row within `restartResetAfter` (30 s) make the deployment `crashloop` until a restart answers its health check; held for `restartCap` (5 min, the longest wait between restarts), so the alert spans the short `active` gaps of a loop that keeps crashing and clears 5 min after the last one | `tw ls` shows the deployment as `crashloop` with the attempt count and the process's last lines; `tw logs <workload> --console` has its output. Fix and `tw deploy`, or wait: it is `active` again on its own once a restart serves ([Crash loops](#crash-loops)) |
| `TailworksRestarts` (warning) | a workload's process restarts often without being a crash loop | `increase(tw_platform_host_restarts_total[1h]) > 3` | `startupRestarts` (3) is how many restarts hostd grants a deploy before failing it; a workload that has served and needs more than that in an hour fails between runs longer than `restartResetAfter` (30 s), which the `crashloop` status doesn't flag; a loop at the `restartCap` (5 min) restarts 12 times an hour, so this covers it too | as above; the counter names the tenant, workload and process (`workerd` or `node`) |
| `TailworksTelemetryDropped` (info) | a workload's OTLP export is dropping data | `sum by (tw_workload, tw_signal) (increase(tw_telemetry_export_dropped_total[10m])) > 0` | the queue is 4096 items per signal and workload, exported every 2 s (`ExportEvery`; metrics every 30 s); the event is instantaneous, so the 10 m window keeps it visible | `tw_telemetry_export_errors_total` says whether the collector refused or didn't answer; check the policy grant from the workload's tags to the collector |

A tenant doesn't see these: they are operator alerts, like the metrics
they read. What a tenant should be told of its own workloads (a crash
loop, say) is a later, separate path.

## Volume bounds

One noisy object can't fill a host's disk:

- a record keeps at most 100 `console.*` lines of 4 KiB each (16 KiB in
  all) and 8 exceptions; `truncated: true` marks a cut;
- each workload writes at most 200 records per second (bursts of 1000) to
  its request log. The rest are dropped and counted, and a
  `kind: "dropped"` record says how many;
- a request log rotates at 8 MiB, keeping one previous file. With
  `tw up --request-log-max-age 168h` (`tw-hostd -request-log-max-age`)
  the host also drops records older than that, every 10 minutes; off by
  default;
- `workerd.log` and the node runtime's `app.log` rotate at 16 MiB the same
  way, and `tw up`'s own `mgmt.log` and `hostd.log` at 32 MiB;
- the export queue is 4096 items per signal and workload; overflow is
  dropped and counted, never buffered to disk.

## Crash loops

A workerd that exits on its own is restarted by hostd. What happens next
depends on whether the deployment ever served:

- **It served** (its workerd answered its health check once): hostd
  restarts it forever, with exponential backoff: 200 ms, 400 ms, 800 ms, …
  doubling to a 5 min cap. The count starts over once a workerd has run
  for 30 s. From the second exit in a row the deployment's status is
  `crashloop`, and its error says how many times it exited, when the next
  restart is, and workerd's last log lines. `tw ls`, `tw ls --json`, the
  admin console and the mgmt API all show it. A crash-looping deployment
  keeps its namespace lease and its nodes; requests get `503
  upstream_unavailable` until a restart answers, and then it is `active`
  again on its own. No `tw deploy` is needed.
- **It never served** (a bad bundle or config, or workerd exits during the
  deploy): after 3 quick restarts the deployment is `failed`, within a few
  seconds, and hostd does not retry it. Fix it and deploy again.

Before each restart hostd SIGKILLs the old workerd's process group and
waits until it is empty, then removes the stale `ingress.sock`, so a
survivor can't keep the socket or the address (issue #43). The hostd log
has one `workerd exited; restarting` line per exit (`pid`, `attempt`,
`backoff`, the log tail) and `workerd recovered` when it serves again.
`tw logs <workload>` shows workerd's own output. On `/metrics`,
`tw_workloads{tw_workload_status="crashloop"}` counts the deployments in
that state and `tw_platform_host_restarts_total` every restart; the
`TailworksCrashLoop` and `TailworksRestarts` [alert rules](#alert-rules)
read them.
