Last update: 2026-12-10 12:25 PT. Merged master (#766 Python Workflows); ADR numbered 058 (Accepted); make lint test and e2e-upgrade pass.

# py-snapshots-426: Pyodide memory snapshots (issue #426)

Design and measurements: [ADR-058](../docs/design/adr/058-python-snapshots.md),
which amends ADR-055.

## Built

- **Process tier.** hostd produces a Pyodide baseline snapshot once per
  (workerd binary SHA-256, compatibility date/flags).
  - It runs a one-off sandboxed `workerd test` of a platform-written config
    with no tenant code; only its work dir is writable, and it has no
    network.
  - It checks the output's header and type, records its SHA-256, and
    renames it into `<pyodide dir>/snapshots/<key>/`.
  - The digest is checked before every start; a mismatch means the
    snapshot is produced again.
  - tenant-py loads it read-only from inside the Pyodide dir, so no sandbox
    rule changed.
  - Code: `hostd/pysnapshot.go`, `hostd/gen/pysnapshot.go`.
- **microVM tier (ADR decision 5, decided on #426).**
  - hostd sends the same host-made baseline in the VM's bundle
    (`pysnap/snapshot.bin` in the instance dir: the config drive or the
    pool/restore load), with its SHA-256 in `GuestConfig` /
    `Load.PySnapshotSHA256`.
  - guestd checks the file before starting workerd and adds the load flags
    only on a match. On a mismatch it removes the file and starts without
    it.
  - hostd sends a snapshot only when the guest image's `manifest.json`
    names the host's workerd: the same binary SHA-256, or both the pinned
    release. Otherwise the VM starts without one.
  - A microVM host now fetches the pinned bundles once to make the
    snapshot.
  - Code: `hostd/pysnapshot_vm.go`, `hostd/vm/guestworkerd.go`,
    `guest/tw-guestd/pysnap_linux.go`, plus small wiring in
    `guest/proto`, `hostd/sandbox`, `hostd/vm` and `hostd/workload.go`.
- **The flag.** tenant-py always runs with
  `disable_python_dedicated_snapshot`. docs/python.md states the
  consequence: apps whose date or flags select dedicated snapshots run
  their top level at every cold start, not once at deploy as on
  Cloudflare, until #768.
- **Measurement tools.** `scripts/pysnap-bench/` and
  `hostd/vm:TestPySnapBench`.
- **Docs.** docs/python.md "Cold starts", the COMPAT.md `python` row, the
  ADR, `changes/py-snapshots-426.md`.

## Measured (medians; full tables in the ADR)

FastAPI example, cold start as no snapshot / baseline / dedicated:

- **Process tier:** macOS 1477 / 895 / 195 ms; Linux arm64 1664 / 1105 / 246 ms.
- **Guest only:** vz 2162 / 1604 / 787 ms; Firecracker arm64 (nested)
  2702 / 2171 / 1288 ms.
- **Through hostd on vz** (TestE2EVMPython, deploy to active; 7
  alternating rounds; load average 17 to 31): 3.02 s with the baseline
  sent, 3.53 s without. Within each round the snapshot was faster by a
  median of 0.8 s.
- **Not measured:** Firecracker amd64. The amd64 KVM test host was
  stopped, and I didn't start it.

## Findings

- A baseline is deterministic and holds no app code.
- A dedicated snapshot holds app code. workerd runs another workload's
  dedicated snapshot (verified), and it doesn't check snapshot bytes. That
  is why #768 scopes dedicated snapshots per deployment.
- Flaky test seen under load, unrelated to this branch: #772
  (TestContainerPolyfill/InactivityTimeout).

## Tests run after merging #766 and numbering ADR-058 (2026-12-10 12:25)

- **Merge:** one conflict, in the COMPAT.md `python` row. I took master's
  regenerated table and re-applied only this branch's text: the snapshot
  sentence and three test names.
  `hostd/gen/python.go` and `docs/python.md` merged cleanly. Workflows run
  in tenant-py, so there is still one Python worker per instance.
- **`make lint`:** pass.
- **`make changes-check`:** ok.
- **`make test`** (local, load average about 27): pass.
- **`make e2e-upgrade`:** pass (TestUpgradePreviousToCandidate).
- **Landlock, Lima twd-dev:**
  - `go test -count=1 -run "TestPythonBaselineSnapshot|TestPythonWorkerSandboxed|TestCheckPySnapshot|TestVerifyPySnapshot|TestGuestPySnapshot|TestGuestWorkerdMismatch|TestPythonWorkflowSurvivesRestart|TestPythonQueues|TestPythonRPC" -v ./hostd/`: pass.
  - `go test -run "TestPython|TestGeneratePython" ./hostd/gen/`: pass.
  - `go test ./guest/... ./hostd/vm/`: pass.
- **vz, same guest image** (the merge changed only comments under `guest/`):
  - `go test -tags e2evm -run TestE2EVMPython .`: pass. TestE2EVMPython
    restores the baseline, and TestE2EVMPythonWorkflows (new from #766)
    passes with it.
  - The other-build manifest copy: TestE2EVMPython passes with no
    snapshot.

## Earlier test runs (2026-12-10, after the first merge of origin/master)

- **`make lint`:** pass.
- **`make test`:** one failure, `hostd:TestContainerPolyfill/InactivityTimeout`
  ("running after the inactivity stop", load average 26). It's unrelated
  and filed as #772. Then:
  - `go test -race -count=3 -run TestContainerPolyfill ./hostd/`: pass.
  - `go test -race -count=1 -timeout 20m ./hostd/...`: pass.
  - Every other package passed in the `make test` run.
- **e2e-vz, run by hand** with assets built from this branch in a private
  Lima dir (`~/pysnap-vz`) into `dist/pysnap-vz`, because
  `make e2e-vz`'s vz-assets step builds in Lima's shared `/tmp`:
  - `TW_VZ_VMM=bin/tw-vz TW_VM_KERNEL=… TW_VM_ROOTFS=… go test -count=1 -v -run 'TestVZ|TestDgram' ./hostd/vm`: pass.
  - `cd e2e/vm && go test -tags e2evm -count=1 -v -timeout 15m .`: pass. All
    tests pass, including TestE2EVMPython (it requires a restored baseline).
    TestE2EVMPythonSnapshot and TestE2EVMSnapshot skip on vz.
- **Mismatch, end to end on vz:** `go test -tags e2evm -count=5 -run 'TestE2EVMPython$'`
  with an image copy whose manifest names workerd 1.20261121.1: pass 5/5
  (no snapshot, the app works). The matching image passed 5/5 with the
  baseline.
- **Firecracker arm64 in Lima** (sudo, `~/fc/vmlinux` + this branch's
  rootfs): `e2evm.test -test.run TestE2EVMPython` passes for both
  TestE2EVMPython (pool load) and TestE2EVMPythonSnapshot (VM snapshot
  restore), each with the baseline restored.
- **Landlock, Lima twd-dev:**
  - `go test -count=1 -run "TestPythonBaselineSnapshot|TestPythonWorkerSandboxed|TestCheckPySnapshot|TestVerifyPySnapshot|TestGuestPySnapshot|TestGuestWorkerdMismatch" -v ./hostd/`: pass.
  - `go test ./guest/... ./hostd/vm/`: pass (includes `guest/tw-guestd:TestPySnapshotArgs`).
- **macOS:** the same hostd tests pass under Seatbelt.
- **`TW_COMPAT_ONLY='^py-' make e2e-compat-dev`** (at HEAD): pass, all 17
  Python examples under `tw dev`.
- **Skipped:** `make e2e-compat` needs tailnet credentials.
