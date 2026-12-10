Last update: 2026-12-10 PT. Built to the maintainer's decision on #425 (option A + kill hook + explicit `tailnet()`).

# Python Durable Objects with their own node (#425)

Branch `py-do-node-425`, PR #765. Design: `docs/design/adr/python-do-node.md`
(ADR-python-do-node, amends ADR-055 decisions 3 and 4).

## What's built

- `hostd/bundle/python.go`: a Python class listed in `tailnet.objects` with
  tags is node-backed, egress `workload`; `"egress": "object"` and `public`
  are refused; a class left out or `"node": false` stays internal.
  `bundle.Class.EgressSet` records the written egress.
- `hostd/gen/pydo.go` (new): the platform's `Host_<Class>` (mode `"py"`)
  in front of each Python object (`PY_<Class>` bound only into the
  platform), `tenant-py`'s binding for the class is the Host namespace,
  `__TW` (TailnetApi) in `tenant-py`, `disable_ctx_exports` on `tenant-py`,
  and the generated kill hook in `_tw_main.py` (`_tw_kill`, `__init__` and
  `alarm` wrappers).
- `hostd/gen/js/platform.js`: `isPy`, the Host's `hostFacet`/kill/alarm for
  py mode (`pyKillSweep`: the hook, repeated from the Host's alarm until
  the object reports no alarm and no running handler), `_tw*` refused
  through the Host, and a claimed `as` for a Python class acts only if
  hostd's `ensure` accepts it.
- python template `tailworks.py`: `tailnet(env, request)` /
  `tailnet(env, obj=self)` with `admit`, `get`, `spawn`, `ready`, `kill`,
  `self`, `audit`; `TailnetError`.
- Docs: docs/python.md ("Objects with a node"), docs/egress-modes.md,
  COMPAT.md `python` row, README, alternatives.md, the template README,
  `changes/py-do-node-425.md`.

## Findings

- The spike's facts are in the ADR's "Measured" list. Notably,
  `ctx.abort()` from Python wedges every object in `tenant-py`, so the
  kill hook never aborts.
- Mutation check: with the hook call removed from the Host, the gen test's
  "alarm set before the kill" and "alarm running at the kill" cases both
  fail (the alarm runs after the kill). The handler-side `finally` delete
  and the hook's wait-then-delete each close the mid-run race alone.

## Tests

- `go test ./hostd/gen/ -run 'TestGeneratePythonDONode|TestPythonDONode'`: pass
- `go test ./hostd/ -run TestPythonDONode`: pass (Seatbelt on macOS)
- Lima `twd-dev` (Landlock), `git archive HEAD` into `~/pydo`, npm ci + js
  build: `go test -run "TestPythonDONode|TestPythonWorkerSandboxed|TestPythonRPC" ./hostd/`
  pass; `go test -run Python ./hostd/gen/` pass
- vz microVM: `go test -tags e2evm -run TestE2EVMPythonDONode ./e2e/vm`
  with the `VZ_ENV` paths: pass
- `make lint`: pass. Full-suite results are in the PR body.
