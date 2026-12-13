---
kind: feature
upgrade: [protocol]
---
`tw upgrade` warns before it stops tailworks when stateful workloads would
pause (issue #909). Hosts added with `tw host add` can't heartbeat while
mgmt restarts, and after 30 s without one they stop every workload with
Durable Objects (or Workflows) in a class not marked `"fence": "never"`,
until mgmt answers again. `tw upgrade` now counts those workloads and
prints one line on stderr, `warning: 2 stateful workloads pause if mgmt is
down longer than 30 s (fence); see docs/upgrading.md`; `tw upgrade --plan`
lists it among the plan's warnings. For that, `GET /v1/deployments` items
and `GET /v1/deployments/{id}` carry `fence`, the boolean mgmt already
sends hosts in each assignment.

`tw image public ls` no longer panics on a digest shorter than 19
characters (a malformed record, or a future digest format): it prints such
a digest whole and shortens only longer ones (issue #984).

Operator action: none.
