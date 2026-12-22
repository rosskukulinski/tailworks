---
kind: feature
upgrade: []
---
`deploy/observability/` is a tailnet-only OpenTelemetry backend for
tailworks: a Tailscale node (`tag:otel`) plus Grafana's otel-lgtm image
(OpenTelemetry Collector, Prometheus, Loki, Tempo, Grafana) in one
`docker compose up`. It receives `tw telemetry set --otlp http://otel:4318`,
scrapes every host's and mgmt's `/metrics`, and ships two dashboards
(tailworks · Workloads, tailworks · Platform) and alert rules on the
platform metrics. `deploy/observability/sandbox.sh up` runs it all against
a throwaway Headscale tailnet with a demo workload.

Fix: `tw_do_wakeups_total` now counts plain Durable Object classes. It only
counted facet (Host) objects, so most apps showed no wakeups.
