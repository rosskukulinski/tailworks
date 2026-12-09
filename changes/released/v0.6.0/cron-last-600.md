---
kind: fix
upgrade: [schema-expand, protocol]
---
Cron triggers no longer rerun a minute after a workload moves to a host
whose clock is behind the old host's, or whose clock steps back after the
move (#600). hostd now reports the last minute whose triggers it ran in
its heartbeat (`DeploymentReport.cronLast`), mgmt keeps the latest per
workload, and the workload's assignment on its new host carries it
(`Assignment.cronLast`). The new host runs no trigger for that minute or an
earlier one. A minute more than 15 minutes ahead of the clock is ignored,
on both sides.

A new store table, `workload_cron_last`, holds the minute. During a rolling
upgrade, an older hostd doesn't report it and an older tw-mgmt doesn't hand
it over; the workload then behaves as before.
