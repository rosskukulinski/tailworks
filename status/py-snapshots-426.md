Last update: 2026-12-10 10:30 PT. Baseline Pyodide snapshots are built for the process tier; microVM delivery and dedicated snapshots wait on a decision (#426).

# py-snapshots-426: Pyodide memory snapshots (issue #426)

Design and measurements: [ADR-python-snapshots](../docs/design/adr/python-snapshots.md),
which amends ADR-055.

## Built

- **Producing the baseline.** On the process tier, hostd produces a Pyodide
  baseline snapshot once per (workerd binary SHA-256, compatibility
  date/flags). It runs a one-off `workerd test` of a platform-written config
  with an empty main module and no tenant code (`gen.PythonBaselineConfig`).
  That run is under the host's sandbox: only its work dir is writable, and
  it has no network.
- **Checking and storing it.** hostd checks the header (magic, type
  `baseline`, memory ending on a whole 64 KiB page) and records the
  SHA-256. It renames the result into `<pyodide dir>/snapshots/<key>/`. The
  digest is checked before every start, and a mismatch means it is
  produced again. Code: `hostd/pysnapshot.go`.
- **Loading it.** tenant-py's workerd gets `--python-snapshot-dir <dir>
  --python-load-snapshot snapshot.bin`. The dir is inside the Pyodide dir,
  which is already read-only to the sandbox, so no sandbox rule changed.
  The wiring is in `hostd/pyodide.go`, plus one field and one call in
  `hostd/workload.go`.
- **The flag.** tenant-py always runs with
  `disable_python_dedicated_snapshot`, and drops `python_dedicated_snapshot`.
  Apps dated 2025-10-16 or later default to dedicated mode and would refuse
  a baseline. The flag only selects the snapshot type. Code:
  `hostd/gen/pysnapshot.go`; `hostd/gen/python.go` changes one line.
- **Measurement tools.** `scripts/pysnap-bench/` (process tier) and
  `hostd/vm:TestPySnapBench` (vz / Firecracker; skipped without
  `TW_PYSNAP_*`).
- **Docs.** docs/python.md has a new "Cold starts" section, and the
  "different from Cloudflare" list is updated. The COMPAT.md `python` row
  no longer says "no memory snapshots"; it now qualifies them.

## Measured (medians; full tables in the ADR)

Cold start, as no snapshot / baseline / dedicated:

- **FastAPI example, process tier:**
  - macOS: 1477 / 895 / 195 ms
  - Linux arm64: 1664 / 1105 / 246 ms
- **FastAPI example, microVM:**
  - vz: 2162 / 1604 / 787 ms
  - Firecracker arm64, nested: 2702 / 2171 / 1288 ms
- **Not measured:** Firecracker amd64. The amd64 KVM test host was stopped,
  and I didn't start it.
- **RSS:** about the same in every mode.

## Findings

- A baseline is deterministic (the same SHA-256 across apps, runs, and
  darwin and linux) and holds no app code.
- A dedicated snapshot holds the app's code. workerd will load any
  workload's dedicated snapshot into another worker with the same packages
  and run the first workload's code (verified). workerd doesn't check
  snapshot bytes: an altered string was served.

## Open (needs-decision on #426)

- **microVM delivery.** Recommended: ship the host-produced baseline in the
  load bundle, only when the host's workerd build matches the guest's.
- **Dedicated snapshots.** Whether the bigger gain is worth handling tenant
  data per deployment. The design sketch is in ADR decision 6.

## Tests run

- **`TestPythonBaselineSnapshot`, `TestCheckPySnapshot`,
  `TestVerifyPySnapshot`, `TestPythonWorkerSandboxed`:**
  - macOS (Seatbelt): `go test -count=1 -run 'TestPythonBaselineSnapshot$' -v ./hostd/` passes.
  - Lima twd-dev, Linux arm64 (Landlock): `go test -count=1 -run "TestPythonBaselineSnapshot|TestPythonWorkerSandboxed|TestCheckPySnapshot|TestVerifyPySnapshot|TestPythonQueues|TestPythonRPC" -v ./hostd/`
    passes, and `go test -run TestPython ./hostd/gen/` passes.
  - The test was also checked against a broken build: with snapshot loading
    disabled, it fails ("loaded=False").
- **`make lint`** (local, after merging origin/master) passes.
- **`make test`** (local; mbp was unreachable) passes.
- **`TW_COMPAT_ONLY='^py-' make e2e-compat-dev`** passes: all 17 Python examples under `tw dev`, which now uses the baseline.
- **Skipped:**
  - `make e2e-compat`: it needs tailnet credentials.
  - `make e2e-vm` / `e2e-vz`: the microVM tier is unchanged. The microVM measurements used `hostd/vm:TestPySnapBench` with a guest image built from this branch.
