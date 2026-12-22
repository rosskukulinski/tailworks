---
kind: fix
upgrade: [protocol]
---
A planned move (`tw deploy --replace`, `tw host drain`) no longer runs a
cron trigger's minute a second time on the new host when the old host ran
it a moment before the move (issue #1130). The new host used to learn the
old host's last minute only from its heartbeat, every 3 s. Now mgmt asks
the old host for it just before it moves the lease (a new push,
`POST /v1/push/cron-handover`), and the old host stops the workload's
triggers from then on. Only workloads with cron triggers pay the extra
round trip; an old host that doesn't answer within 2 s leaves the move as
it was. An unplanned takeover (the old host died or was cut off) stays at
least once for a minute run within a heartbeat of the failure
(`docs/cron-triggers.md` "Delivery").

Operator action: none. A host from before this release answers the push
with 404, and mgmt moves the workload as before.
