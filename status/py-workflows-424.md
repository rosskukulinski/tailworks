Last update: 2026-12-10 10:00 PT. Python Workflows run (issue #424): a generated JavaScript Workflow class in the front forwards each run to the Python class; approvals and the send guard stay JavaScript.

# py-workflows-424

Design: `docs/design/adr/python-workflows.md` (`ADR-python-workflows`,
amends ADR-055 decision 7 and adds decision 11; to be numbered/folded at
merge).

## What changed

- `hostd/bundle/python.go`: `workflows` is no longer refused for a Python
  app; a Python Workflow class name starting with `__TW` is (the front's
  own names).
- `hostd/gen/pyworkflows.go` (new): for each Python Workflow class the front
  module `__tw_py.js` exports a JavaScript `WorkflowEntrypoint` of the same
  name whose `run(event, step)` calls `run()` on the Python class in
  `tenant-py` over a front-only binding `__TW_PY_WF_<Class>` (entrypoint =
  the class), passing the step as an `RpcTarget` (`do`, `sleep`,
  `sleepUntil`, `waitForEvent`). The engine, `workflowsEngine`,
  `wrapWorkflowClass` in `__tw_main.js` and the platform's `WF_<name>` are
  the JavaScript path unchanged (`gen.go`, `workflows.go` untouched).
- `hostd/gen/python.go`: the front module gets those classes, the front the
  bindings, and `tenant-py` the Workflow bindings (`env.<binding>` over
  `WorkflowGate`).
- Docs: `docs/python.md#workflows`, the COMPAT.md `python` row, README,
  `docs/alternatives.md`. `changes/py-workflows-424.md`.
- e2e/compat: `py-workflows` is a passing project (probe: `/start`, the
  final step's log line; the example's `/status/<id>` is called and noted,
  not checked, see below). `make compat-upstream` regenerated the tables.

## Findings (spike, pinned workerd 1.20261208.1)

- The engine can drive a Python `WorkflowEntrypoint` directly (engine in
  `tenant-py`), and the send guard holds that way too (the gate). But then
  nothing reports approval waits, so a Python Workflow's approval could
  never be decided (`approval_not_pending`). Reporting from Python would be
  a second copy of `installApprovalWaits` (ADR-055 decision 4). Chose the
  JavaScript forwarder instead; it ran the same programs with the same
  results.
- No `python_workflows*` flag needed at the example's date (2025-11-02);
  flags pass through unchanged.
- The example's `/status/<id>` returns 500 on plain workerd too (a bare
  config with no tailworks code): the built-in SDK's `status()` returns the
  binding's promise unawaited, so `Response.json()` gets a
  `PyodideFuture`. The vendored `workers-runtime-sdk` 1.9.7 awaits it.
- A `dict` returned from `run()` itself must be converted with `to_js`, or
  the instance errors with `DataCloneError` (both paths; the SDK converts
  step results only).

## Tests

- `go test ./hostd/gen -run 'PythonWorkflows' -count=1`: PASS
  (`TestPythonWorkflows`: steps with depends/concurrent, a retry, sleeps,
  `sleep_until` + terminate, app-sent `approval`/`approval-*` refused,
  approval wait reported once, platform-delivered approval, `approver`
  stripped from an app event; `TestGeneratePythonWorkflows`).
- `go test ./hostd -run TestPythonWorkflowSurvivesRestart -count=1`: PASS
  (macOS, and in Lima twd-dev Linux arm64 with Landlock, together with
  `TestPythonWorkerSandboxed`): wait listed, app approval refused, hostd
  restart, both instances still waiting, event resumes one, a tailnet
  identity with the approve grant decides the other (forged approver
  ignored).
- `go test ./hostd/bundle -run Python`, `go test ./cmd/tw -run TestDevPython`: PASS.
- `TW_COMPAT_ONLY='^py-workflows$' go test -tags e2ecompat -run TestCompatDev ./e2e/compat/`: PASS.
- `TW_COMPAT_ONLY='^py-workflows$' make e2e-compat` (real tailnet): PASS.
- `make compat-upstream DEV=… DEPLOYED=…` from those two runs (partial runs
  merged over the recorded results, as the tool does; the other examples
  were not rerun).
- e2e-vz subset on this Mac (vz assets rebuilt with
  `TW_DEV_VM=twd-dev sh scripts/vz-assets-lima.sh`):
  `go test -tags e2evm -run 'TestE2EVMPythonWorkflows$|TestE2EVMPython$|TestE2EVMWorkflows$' ./e2e/vm`: PASS
  (the Python instance keeps waiting across a VM kill, then completes).
- `make lint`: ok. `make test` (local; mbp unreachable): ok.

## Gaps / next

- The example's `/status/<id>` (upstream SDK bug, above).
- Linux microVM (`make e2e-vm`, Firecracker/KVM) not run.
