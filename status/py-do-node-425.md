Last update: 2026-12-10 PT. Spike done, design drafted, stopped at a decision (#425, `needs-decision`).

# Python Durable Objects with their own node (#425)

Branch `py-do-node-425`. Design draft: `docs/design/adr/python-do-node.md`
(ADR-python-do-node, amends ADR-055 decision 3).

## What was done

- Spiked the issue's options on the pinned workerd (1.20261208.1) with a
  throwaway two-worker config (a JavaScript platform worker and a Python
  worker, SQLite DO storage). The measured facts are in the ADR's
  "Measured" list. Headlines:
  - A platform DO can front a Python DO in another service (fetch and any
    RPC method through a Proxy), and Python can hold that platform DO as its
    binding. The create ticket reaches the platform through a Python
    `stub.fetch(request)`.
  - A platform kill flag gates every call through the Host, but an alarm
    the Python object set earlier still runs, and `ctx.abort()` from Python
    wedges the whole Python worker (every object).
  - `ctx.exports` lets Python code reach the raw class; `disable_ctx_exports`
    on `tenant-py` closes it.
  - The Worker Loader accepts a Python main module; a Python facet gets
    per-object egress through `globalOutbound` props with no wrapper code,
    and `ctx.facets.abort` stops it cleanly. Cost: about 25 to 40 MiB and
    0.7 s cold start per object (one Pyodide per object); facets can't set
    alarms.
- No code changed. The spike files were not committed (the ADR describes
  them).

## Open decision (maintainer)

Asked on #425: platform-fronted plain object (workload egress, no
per-object cost, kill gap for alarms unless a generated Python kill hook)
vs per-object facets (own egress, ~25 to 40 MiB per object, no alarms) vs
shared-isolate facets; and how Python code admits new names (explicit
`tailworks.py` helper over a `TailnetApi` binding, implicit ticket on a
forwarded request, or no creation from Python). Recommendation: A + A1 +
(i), with `disable_ctx_exports`.

## Tests

Docs-only branch (`sh scripts/docs-only.sh` exits 0): `make lint-docs
test-docs`. Results in the PR body.
