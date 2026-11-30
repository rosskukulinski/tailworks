---
kind: fix
upgrade: [schema-expand, protocol]
---
A Durable Object's storage doesn't move with its workload, and now a move
back doesn't bring an old copy back either. When a workload returns to a
host that ran it before (a move, a takeover, or a deploy elsewhere after an
undeploy, then back), that host discards its old copy of the workload's
Durable Object storage before it starts the workload, so the objects start
empty there as on any new host: Workflow instances, Agent state and lock
holders from before the move don't resume (#565). The approvals that were
still pending in that copy go with it, and `tw approvals` lists a pending
approval only from the host that holds its workload's lease now.

`tw undeploy` and then a deploy again on the same host (or a preview
deployed again by its alias where `tw promote` undeployed it) keeps the
storage, as before, and its Durable Objects now answer again with their
state. Before, each one answered `410 killed` until the workload landed on
another host (#577).

mgmt tracks where each lease's run on its host began (a store migration
adds two columns to `leases`) and sends it to hosts in their assignments
(`leaseSince`). Storage written before this release resumes once on a move
back (it has no record of when it was written); an older mgmt sends no
`leaseSince`, and hosts keep their storage as before.
