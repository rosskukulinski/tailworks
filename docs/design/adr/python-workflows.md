# ADR-python-workflows: Python Workflows (amends ADR-055)

**Date:** 2026-12-10
**Status:** Proposed (branch `py-workflows-424`; issue #424). Amends
[ADR-055](055-python-workers.md) decision 7, which refused `workflows` for
a Python app, and adds a decision 11. To be folded into ADR-055 when
merged.

## Context

- A Cloudflare Python Workflow is a `WorkflowEntrypoint` subclass in the
  Worker's Python main module, bound under `workflows` in wrangler config.
  Its `run(self, event, step)` uses the `workers` SDK's step wrapper:
  `@step.do(name, depends=[…], concurrent=…, config=…)` decorators,
  `step.sleep`, `step.sleep_until`, `step.wait_for_event(name, type,
  timeout=…)`.
- JavaScript Workflows run on workerd's built-in engine
  (`/workerd/workflows.js`, ADR-040). The tenant worker names the engine in
  `workflowsEngine`; each Workflow class is wrapped in `__tw_main.js` by
  `wrapWorkflowClass` (`hostd/gen/js/tw-rt.js`), which guards `env` and
  installs `installApprovalWaits`: a `waitForEvent` for an `approval` or
  `approval-*` event is reported to hostd (a durable step), so the wait is
  listed and can be decided by a tailnet identity (ADR-047,
  docs/approvals.md). Every Workflow binding the app holds is the
  `cloudflare-internal:workflows-api` wrapper over the platform's
  `WorkflowGate`, which refuses an app-sent approval event
  (`approval_requires_identity`) and strips any `approver` from other
  events.
- A JavaScript module can't import a Python one in workerd (ADR-055), so
  `wrapWorkflowClass` can't wrap a Python class by import.

Measured on the pinned workerd (1.20261208.1), with a throwaway config and
then the generated one:

1. **The engine drives a Python class.** A Python worker with
   `workflowsEngine` naming its `WorkflowEntrypoint` subclass runs the
   example: steps with `depends` and `concurrent=True`, retries,
   `sleep`, `sleep_until`, `wait_for_event`, `terminate`. No flag beyond
   `python_workers` is needed at the example's compatibility date
   (2025-11-02): the runtime's `python_workflows` flag, which routes
   `run()` through the SDK's step wrapper, is on for it.
   `python_workflows_implicit_dependencies` only changes the `step.do`
   signature (dependencies from parameter names); tailworks passes the
   app's flags to the Python worker unchanged, so both forms behave as on
   Cloudflare.
2. **The engine can also drive a JavaScript class that forwards to the
   Python one.** A JavaScript `WorkflowEntrypoint` in the front whose
   `run(event, step)` calls `run()` on the Python class over a service
   binding to `tenant-py` (entrypoint = the class), passing the step as an
   `RpcTarget` with `do`, `sleep`, `sleepUntil` and `waitForEvent`,
   runs the same program with the same results. `step.do`'s callback
   crosses back as an RPC stub; return values and errors cross as
   structured clones. A wait survives a hostd restart and a VM kill, and
   a `dict` returned from `run()` unconverted fails the same way with
   either path (`DataCloneError`).
3. **The send guard needs nothing new.** `WorkflowGate` is the only
   Workflow API the app holds, in `tenant-py` too: Python's
   `send_event(type="approval")` gets `approval_requires_identity`, and
   an `approver` in another event's payload is removed.
4. **The wait report does.** Without a JavaScript layer in the run path,
   nothing reports a Python Workflow's approval wait to hostd, so it is
   never listed and can't be decided: `tw approve` answers
   `approval_not_pending` and the instance waits until its timeout.
5. The example's `/status/<id>` route fails on plain workerd too
   (`Object of type PyodideFuture is not JSON serializable`): at its
   compatibility date the built-in SDK's `status()` returns the binding's
   promise unawaited. The vendored `workers-runtime-sdk` (1.9.7) awaits it.
   Not a tailworks gap.

## Decision

11. **A Python Workflow runs on the JavaScript engine through a generated
    JavaScript class in the front.** For each Python Workflow class, the
    front module (`__tw_py.js`) exports a JavaScript `WorkflowEntrypoint`
    of the same name whose `run(event, step)` calls the Python class's
    `run()` in `tenant-py` over a front-only binding
    (`__TW_PY_WF_<Class>`, entrypoint = the class), with the step behind
    an `RpcTarget`. Everything else is the JavaScript path unchanged: the
    tenant's `workflowsEngine` names the front's class, `__tw_main.js`
    wraps it with `wrapWorkflowClass`, the engine's instances live in the
    tenant's namespace on the workload's DO storage, and the platform binds
    the engine (`WF_<name>`) for approval delivery. So the approval-wait
    report and the guarded `env` are the same JavaScript code at the same
    enforcement point as for a JavaScript Workflow; nothing
    security-relevant is written in Python. `tenant-py` gets the
    Workflow bindings (`env.<binding>`, the workflows-api wrapper over
    `WorkflowGate`) so Python code creates and drives instances, and the
    gate keeps approvals tailworks'. Class names starting with `__TW` are
    reserved for a Python Workflow (the front's own names).

Decision 7 is amended: `workflows` is no longer refused for a Python app.
Containers still are.

## Consequences

- python-workers-examples' `workflows` runs unmodified under `tw dev` and
  deployed (`py-workflows` in the compat suite).
- A Python Workflow's approval wait is listed and decided as a
  JavaScript one's (`tw approve`, the admin UI, `POST /_tw/approvals/…`),
  and the Workflow sees the approver's verified identity.
- Each step crosses the front–`tenant-py` binding: the step call out, the
  callback back. Both are in-process service-binding calls in the same
  workerd.
- A Python Workflow instance is a Durable Object of the engine on the
  workload's storage, as a JavaScript one: it survives a hostd restart and
  a VM kill on the microVM tier, and a move leaves it behind
  ([moves](../../approvals.md#moves)).
- `step.do` results and the value `run()` returns must be what the SDK can
  send to JavaScript: as on Cloudflare, a step's return value is converted
  by the SDK, but a `dict` returned from `run()` itself must be converted
  by the app (`to_js(…, dict_converter=Object.fromEntries)`), or the
  instance errors with `DataCloneError`.

## Alternatives considered

- **The engine drives the Python class directly** (measurement 1): the
  `workflowsEngine` and the engine's instance namespace move to
  `tenant-py`. Simpler config, and sends stay guarded (measurement 3), but
  approval waits aren't reported (measurement 4), so approvals by tailnet
  identity wouldn't work for Python. Reporting them from Python would be a
  second copy of `installApprovalWaits`, which ADR-055 decision 4 rejects.
  Rejected.
- **Wrap the engine's step inside the engine worker**: the engine is
  workerd's bundled module; tailworks doesn't patch it. Rejected.
