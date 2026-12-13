---
kind: feature
upgrade: []
---
`GET /metrics` now carries the platform's own health as `tw.platform.*`
(issue #901), next to the tenant-facing metrics. On mgmt: host heartbeats
(rate, duration histogram, lease renewals that failed), store statement
latency and errors by verb and table, hosts by status, live objects by
status, reaper kills by reason, pending device deletes, the audit outbox
depth and chain appends, the store clock offset and sync age, live
replicas, and API error responses by code (`version_skew` among them). On
hostd: the heartbeat's age, a fenced flag, workload process restarts and
pending audit records. Counters end in `_total`, durations in `_seconds`,
conditions are `0`/`1` gauges, so alert rules read naturally; every metric
is in `docs/observability.md`.

A `-local-dev` mgmt also answers `GET /metrics` on its unix socket (host
token required, as for every request on it), the way hostd's operator
socket does, so `tw dev` and the test suites can scrape a mgmt that has no
tailnet node. Port 9464 on the tailnet node is unchanged.
