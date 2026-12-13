---
kind: feature
upgrade: [schema-expand, protocol, cli-json]
---
One mgmt replica at a time runs the reaper (TTL expiry, sub-agents of a dead parent, pool nodes that never joined), under the store lease `reaper`; the others skip, and take over within three reap intervals if it stops. A pass reads only live objects, through a new `(status, created_at, id)` index on `objects`, and classifies them in one query instead of a lookup per sub-agent.

The reaper now has a blast-radius cap: a reap reason that applies to more than 100 live objects in one pass (`tw-mgmt -reap-max-kills`; -1 for no cap) is halted instead of killed. The refusal is logged, recorded as a `reap_halted` audit record, and shown by `tw status` and `GET /v1/status` (`reaper`) until an operator kills those objects or raises the cap. `tw.platform.objects` is now counted on every reaper tick rather than taken from the pass.

Operator action: none. The migration adds an index; the new flag defaults to 100.
