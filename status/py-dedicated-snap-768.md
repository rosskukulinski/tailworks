Last update: 2026-12-10 14:40 PT. Dedicated per-deployment Pyodide snapshots built on the process and microVM tiers (#768); the ADR-058 amendment records the design and measurements.

# py-dedicated-snap-768: dedicated Pyodide snapshots (issue #768)

Follows [py-snapshots-426](py-snapshots-426.md) (baseline snapshots,
ADR-058). The design was decided on #426. The record is the amendment
section of [ADR-058](../docs/design/adr/058-python-snapshots.md).

## Built

- **Gen.**
  - `gen.PythonWantsDedicated(app)`: the `python_dedicated_snapshot` flag,
    or a date from 2025-10-16 without
    `disable_python_dedicated_snapshot`.
  - `Options.PyDedicated` runs tenant-py with the app's own flags,
    followed by `pyDOFlags`, instead of the forced disable flag.
  - `Options.SnapshotRun` generates a config with no listening socket.
  - `Result.PyDigest` hashes tenant-py's definition (flags, bindings,
    vars, secrets) and its modules. It is identical across serving,
    producer, microVM and Landlock configs.
  - Code: `hostd/gen/pysnapshot.go`, one parameter in `python.go`, and the
    two options and the sockets line in `gen.go`.
- **hostd** (`hostd/pysnapshot_dedicated.go`).
  - At a deployment's first start on a host, it generates the deployment's
    config for a run (scratch DO storage, no cluster, no socket) in hostd's
    run dir. It runs `workerd test --python-save-snapshot` under the host
    sandbox: only the work dir is writable, there's no network, and under
    Landlock no unix sockets (`instance.snapshotRun`).
  - It checks the output's type (`dedicated`) and stores it with
    `meta.json` in `<tenant>/workloads/<name>/pysnap/<deployment>/`. The
    meta binds the tenant, workload, deployment, PyDigest, workerd
    SHA-256 and snapshot SHA-256.
  - It checks all of that before every start. A mismatch is removed and
    made again.
  - Older deployments' snapshots are dropped when a new one is made, and
    `undeploy` drops them all.
  - If the run fails, the instance runs in baseline mode with the baseline,
    as before.
  - `tw dev` (ForceProcessTier) always uses the baseline.
- **Sandbox.** The serving workerd gets one more read-only tree, its
  deployment's snapshot dir (`instance.pyReadOnly` in `pyodide.go`, one
  line in `seatbelt.go`). No write rule is added.
- **microVM.** The dedicated snapshot ships in the VM's bundle with its
  SHA-256 for guestd, like the baseline (`guestPySnapshotFor`), when the
  guest image has the host's workerd build. Otherwise the VM starts
  without a snapshot. The guest is unchanged.
- **Docs.** docs/python.md "Cold starts" now says which apps get which
  snapshot, what the deploy-time run can reach, `tw dev`, and the
  fallback. The "top level runs at every cold start" caveat is now limited
  to baseline apps and `tw dev`. Also the COMPAT.md `python` row, the
  ADR-058 amendment, and `changes/py-dedicated-snap-768.md`.

## Deploy-time run: what it can reach (decided here, documented in the ADR)

- **Real bindings.** The run has the app's real bindings, vars and
  secrets.
- **No I/O.** workerd refuses I/O in global scope ("Disallowed operation
  called within global scope"), which is Cloudflare's rule. Verified on the
  pinned workerd: a top-level `env` read works and lands in the snapshot,
  and a top-level `fetch()` through `run_sync` is refused.
- **Failures.** A failing top level, or a JavaScript object kept in a
  global ("Can't serialize top-level variable"), fails the run, and the
  deployment falls back to the baseline.
- **Secrets.** The snapshot can hold secret values the top level read, as
  the generated config already does. It is kept in the workload's own
  state, readable by that workload only.

## Measured (FastAPI example through hostd, sandboxed, median of 5)

"Deploy" is deploy to first response, including the run. "Restart" is
hostd restart to first response.

| | Deploy | Restart |
|---|---|---|
| Process tier (macOS, load 10–15), dedicated | 2.14 s | 0.41 s |
| Process tier (macOS, load 10–15), baseline | 1.13 s | 1.09 s |
| vz (load 12–21), dedicated | 3.35 s | 1.68 s |
| vz (load 12–21), baseline | 2.40 s | 2.25 s |

## Tests

See the PR's Tests section for the exact commands and results.

- **New:** `hostd:TestPythonDedicatedSnapshot` checks that:
  - B can't load A's snapshot;
  - a tampered snapshot isn't loaded;
  - a redeploy drops the old snapshot, and so does undeploy;
  - the snapshot is readable only by its own workload;
  - an ADR-059 node-class app works.

  I also checked it against a broken build: with the checks disabled, it
  fails (the tampered snapshot is served).
- **New:** `hostd/gen:TestPythonDedicatedConfig`.
- **Updated:**
  - `hostd:TestPythonBaselineSnapshot` (it now opts out explicitly);
  - `e2e/vm:TestE2EVMPython` (dedicated on 3.13 and 3.14, the baseline
    for an opt-out, none for a guest image of another build).
