---
kind: fix
upgrade: []
---
Queues: a push consumer no longer gets the same message twice in one
batch (issue #1141). hostd now extends a batch's leases from the moment
its first message is claimed, through the batch fill and the `queue()`
run. Before, nothing extended them until `queue()` started. If filling
the batch took longer than the visibility timeout (a slow claim on a
loaded host), a fill claim could take the batch's first message again.
That counted an extra attempt, which with a low `max_retries` could send
the message to the dead-letter queue early.
