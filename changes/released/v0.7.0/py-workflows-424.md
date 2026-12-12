---
kind: feature
upgrade: []
---
Python Workflows run on tailworks (#424): a `WorkflowEntrypoint` subclass in
a Python Worker, bound under `workflows` in wrangler config, deploys with
`tw deploy` and runs under `tw dev` instead of being refused. `step.do`
(with `depends`, `concurrent` and retries), `step.sleep`, `step.sleep_until`
and `step.wait_for_event` run on the same built-in engine as JavaScript
Workflows, on both isolation tiers, and instances survive a hostd restart.
Approvals work as for JavaScript: a Python Workflow's approval wait is
listed by `tw approve` and decided only by a tailnet identity with the
approve grant, and app code can't send an approval event. Cloudflare's
python-workers-examples `workflows` example runs unmodified. See
docs/python.md#workflows.
