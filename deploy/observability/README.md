# An observability stack for tailworks

A tailnet-only OpenTelemetry backend with Grafana dashboards for tailworks:
one `docker compose up` gets you somewhere to send
[`tw telemetry set`](../../docs/observability.md#export-to-a-collector-tw-telemetry-set)
and a Prometheus that scrapes every host's and mgmt's
[`/metrics`](../../docs/observability.md#metrics-get-metrics).

```
                       tailnet                         this stack (node "otel", tag:otel)
 workload / object nodes ── OTLP/HTTP :4318 ──▶ ┌──────────────────────────────────────┐
                                                │ OpenTelemetry Collector              │
 tw-mgmt, hosts  ◀── Prometheus scrape :9464 ── │   ├▶ Prometheus (metrics)            │
                                                │   ├▶ Loki (logs)                     │
 your browser ───────────── Grafana :3000 ────▶ │   └▶ Tempo (traces)      Grafana     │
                                                └──────────────────────────────────────┘
```

It is two containers: a Tailscale node and
[`grafana/otel-lgtm`](https://github.com/grafana/docker-otel-lgtm) (the
OpenTelemetry Collector, Prometheus, Loki, Tempo and Grafana in one image),
sharing one network namespace. Nothing listens outside the tailnet except
Grafana on the Docker host's loopback.

| File | |
|---|---|
| `compose.yaml` | the stack |
| `.env.example` | its settings: copy to `.env` |
| `prometheus.yaml` | the OTLP settings and the `/metrics` scrape (replaces the image's) |
| `targets/tailworks.yaml` | the nodes to scrape |
| `alerts.yaml` | alert rules on the platform metrics |
| `grafana/dashboards/` | **tailworks · Workloads** and **tailworks · Platform** |
| `demo/` | `otel-demo`, a workload that exercises every signal, and `load.sh` |
| `sandbox.sh` | all of it against a throwaway Headscale tailnet, to try it out |

## Try it without a tailnet: `sandbox.sh`

```sh
make deps build                       # from a checkout
deploy/observability/sandbox.sh up    # about 2 minutes
open http://127.0.0.1:3000            # dashboards in the tailworks folder
deploy/observability/sandbox.sh down
```

`up` starts Headscale and a client container in Docker
(`scripts/demo-headscale.sh`), runs `tw up` against it with its own state
dir, starts this stack, deploys `demo/`, turns on the OTLP export and sends
load for 10 minutes. `sandbox.sh check` says whether each signal is
arriving. Nothing touches your tailnet or `~/.tailworks`.

## Run it on your tailnet

### 1. The tailnet policy

The stack's node is `tag:otel`. It needs to reach every tailworks node's
metrics port, and each workload that exports needs to reach the collector
from its own node (and from its objects' nodes):

```jsonc
"tagOwners": {
  "tag:otel": ["autogroup:admin"],
},
"grants": [
  // Prometheus scrapes hostd and mgmt.
  {"src": ["tag:otel"], "dst": ["tag:tw-mgmt", "tag:tw-host"], "ip": ["tcp:9464"]},
  // Workloads export OTLP. List each app's workload and object tags.
  {"src": ["tag:tw-wl-support", "tag:tw-support-agent"], "dst": ["tag:otel"], "ip": ["tcp:4318"]},
  // People open Grafana.
  {"src": ["autogroup:member"], "dst": ["tag:otel"], "ip": ["tcp:3000"]},
],
```

### 2. Start the stack

```sh
cd deploy/observability
cp .env.example .env
$EDITOR .env           # TS_AUTHKEY (a key for tag:otel) and GF_ADMIN_PASSWORD
docker compose up -d --wait
```

`TS_AUTHKEY` is a pre-auth key from the admin console with the tag
`tag:otel`, or an OAuth client secret that may assign it, with
`?ephemeral=false&preauthorized=true` appended. On Headscale, use a pre-auth
key created with `--tags tag:otel`, drop `--advertise-tags` from
`TS_EXTRA_ARGS` and add `--login-server=<your Headscale URL>` (Headscale
refuses `--advertise-tags` from a node that doesn't own the tag).

The stack needs `/dev/net/tun` (kernel networking): Docker on Linux,
OrbStack and Docker Desktop all have it.

### 3. Tell it what to scrape

`targets/tailworks.yaml` lists the nodes. The default, `tw-mgmt:9464`, is
right for `tw up` (one node serves mgmt's and the host's metrics). With
separate hosts or mgmt replicas, add each node's MagicDNS name. Prometheus
rereads the file within a minute.

### 4. Turn on the export

For each tenant whose workloads should send logs, metrics and traces:

```sh
tw telemetry set --otlp http://otel:4318
```

Hosts pick it up within a minute. `otel` is the stack's MagicDNS name
(`TS_HOSTNAME`). No headers are needed: the tailnet policy decides who can
send.

### 5. Open Grafana

`http://otel:3000` from any tailnet device the policy allows. Tailnet users
get read-only (Viewer) access without logging in; sign in as `admin` with
`GF_ADMIN_PASSWORD` to edit. Set `GF_ANONYMOUS=false` to require a login.

## The dashboards

**tailworks · Workloads** is the one to start from (it is the home
dashboard): requests, errors and latency per workload, Durable Object
invocations and wakeups, egress and its refusals, and at the bottom the
request records, `console.*` lines and traces. A log line's trace ID opens
the trace in Tempo, and a trace links back to its logs.

The *Metrics from* selector picks one copy of the per-workload metrics:

- **OTLP export** (the default): what the tenant's export sent. The
  logs and traces come only this way.
- **scrape**: the same series from the operator's `/metrics` scrape.
  Use it for workloads whose tenant doesn't export.

Picking both would double-count, so the selector takes one.

**tailworks · Platform** answers "is tailworks itself working": scrape
targets, live/stale/fenced hosts, the store clock and replica agreement,
heartbeat latency, lease renewals, API errors, the reaper, mints by stage,
store statements, and the audit chain's backlog. It reads only the scrape.

Both pick their data sources from variables, so they import into any
Grafana with a Prometheus, a Loki and a Tempo (**Dashboards → New →
Import**). [docs/observability.md#dashboards](../../docs/observability.md#dashboards)
has screenshots and what your Prometheus, Loki and Tempo need for them.

## Alerts

`alerts.yaml` has rules for the platform events that need a person: a
target down, a stale or fenced host, hosts outside the version window,
clock skew, replicas that disagree, failed lease renewals, a broken audit
chain, a stuck audit backlog, a crash loop or frequent restarts, and
dropped telemetry.
[docs/observability.md#alert-rules](../../docs/observability.md#alert-rules)
has one row per rule: what it means, the threshold and why, what to do.
They show in Grafana under **Alerting → Alert rules**. The image runs no
Alertmanager, so nothing is sent: add one to `prometheus.yaml`
(`alerting:`), or recreate the rules as Grafana-managed rules with a
contact point. `go test ./deploy/observability/` checks the file parses
and reads only metrics tailworks exports.

## Keeping data

Everything lives in the `lgtm-data` volume. Prometheus keeps 30 days
(`PROMETHEUS_RETENTION`); Loki and Tempo keep the image's defaults. The
stack is one container per backend process with local disk, sized for a
homelab or a small team. For more, send the export to your own
OpenTelemetry Collector and backends instead: the dashboards and alert
rules work against any Prometheus, Loki and Tempo.

To upgrade, bump `LGTM_IMAGE` or `TAILSCALE_IMAGE` in `.env` and run
`docker compose up -d`.

## Troubleshooting

| Symptom | Check |
|---|---|
| Platform dashboard empty | Prometheus → Status → Targets (`docker compose exec lgtm curl -s localhost:9090/api/v1/targets`): `context deadline exceeded` means the policy doesn't let `tag:otel` reach `tcp:9464` |
| Workloads dashboard empty with *OTLP export* | `tw telemetry` shows the endpoint; `tw_telemetry_export_errors_total` on the scrape (or *Metrics from: scrape*, *Telemetry dropped*) counts failed exports: usually a missing grant from the workload's and objects' tags to `tag:otel` `tcp:4318` |
| Panels say *No data* right after starting | `rate()` needs two samples: the export sends every 30 s, the scrape runs every 30 s |
| The node doesn't join | `docker compose logs tailscale`: `requested tags [tag:otel] are invalid or not permitted` means the key can't assign the tag (on Headscale, drop `--advertise-tags`) |
