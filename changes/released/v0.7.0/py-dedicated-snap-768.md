---
kind: feature
upgrade: [compat-date]
---
Python Workers whose compatibility date is 2025-10-16 or later, or that
set `python_dedicated_snapshot`, now start from a dedicated Pyodide
snapshot, as on Cloudflare. The snapshot is taken after the app's top
level (its imports and globals) has run, so the top level runs once per
deployment instead of at every cold start. With the FastAPI example, a
cold start answers in about 0.4 s instead of 1.1 s on the process tier.

- **When it's made:** hostd makes the snapshot at the deployment's first
  start on each host, which adds about a second to that start. It runs the
  app's top level once in a one-off sandboxed workerd that can write only
  its work directory and has no network.
- **What the top level can do:** read `env` values and compute, as on
  Cloudflare. No I/O is allowed at the top level.
- **Where it's kept:** in the workload's own state directory, bound to the
  workload, deployment, code, vars, secrets and workerd build. It is
  checked before every start and readable only by that workload's workerd.
  A redeploy replaces it, and an undeploy removes it.
- **In a microVM:** it travels in the VM's bundle, like the baseline.
- **Fallback:** if the run fails, the deployment starts from the baseline
  and the reason is logged.

Apps that set `disable_python_dedicated_snapshot`, or are dated earlier,
keep the baseline, and so does every app under `tw dev`.
