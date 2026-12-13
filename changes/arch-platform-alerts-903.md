---
kind: feature
upgrade: []
---
The example Prometheus alert rules (`deploy/observability/alerts.yaml`)
now cover every platform event the December audit found poll-only (issue
#903): a fenced host, a broken audit chain, clock skew, a crash loop and
version skew, next to a stale host, replicas that disagree, failed lease
renewals, an audit backlog and dropped telemetry. Each threshold follows a
timing constant of the platform (ADR-028 "Timing relations") and
`docs/observability.md` "Alert rules" has one row per rule: what it means,
the threshold and why, what to do. Two metrics are added so the rules have
something to read: `tw_platform_audit_chain_ok{tw_audit_chain}` (the last
verification's verdict per chain) and `tw_platform_hosts_skewed`
(registered hosts outside the version window). The crash-loop rule now
reads hostd's own `crashloop` status, so it keeps firing once the restart
backoff reaches its 5 min cap, and `TailworksRestarts` catches a workload
that fails between runs too long to count as a loop. A test keeps every
rule on metrics the registries export and the docs table complete.

Operator action: none. If you copied the earlier `alerts.yaml`, take the
new one: `TailworksHostStale` reads `max` instead of `sum` (a cluster with
several mgmt replicas multiplied the count), `TailworksAuditBacklog`'s
host threshold is one flush batch (1000 records) instead of 100, and
`TailworksCrashLoop` reads `tw_workloads{tw_workload_status="crashloop"}`.
