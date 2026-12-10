Last update: 2026-12-10 PT. Merged master (Python Workflows, ADR-057), scoped disable_ctx_exports, numbered ADR-059.

# Python Durable Objects with their own node (#425)

Branch `py-do-node-425`, PR #765. Design: `docs/design/adr/059-python-do-node.md`
(ADR-059, amends ADR-055 decisions 3 and 4).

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
- `make lint`: pass (after merging origin/master)
- `make test`: one failure, `hostd:TestContainerPolyfill/StreamingStdinKill`
  ("total 932ms", a wall-clock bound; containers aren't touched here).
  `go test -count=3 -run TestContainerPolyfill ./hostd/` passed; filed #770.
  `make test-js`, which `make test` didn't reach after the Go failure:
  pass. mbp was unreachable, so everything ran locally.
- `make e2e-compat`: every project passed or xfailed except
  `ag-mcp-worker-auth`: the real tailnet issued no HTTPS certificate in 8
  minutes (certificate issuance, not the app). `c3-python` passed.
- e2e-vz: the Makefile's two commands, run with `VZ_ENV`
  (`go test -run 'TestVZ|TestDgram' ./hostd/vm`;
  `go test -tags e2evm -timeout 15m ./e2e/vm`): all pass, including
  `TestE2EVMPythonDONode` and `TestE2EVMPython`. The assets were a
  cached copy whose inputs hash matched this tree before the merge
  (workerd 1.20261208.1). I didn't run `vz-assets` itself, because it
  wipes a shared Lima dir.
- `make test-sdk`: pass.

## Follow-up (after #766 landed)

- Merged origin/master and kept both features. COMPAT.md and
  `e2e/compat/upstream-results.json` are master's, with this branch's
  `python` row text applied again.
- `disable_ctx_exports` now applies only when the app has a Python class
  with a node. With such a class, `enable_ctx_exports` is refused at parse
  (`bad_bundle`, an existing code, so docs/errors.md is unchanged). Tests:
  `hostd/bundle:TestParsePython` (enable with no node class is accepted;
  enable with a node class is refused), `hostd/gen:TestPythonCtxExportsKept`
  (no node class: the flag is not set and `self.ctx.exports` works), and
  `hostd/gen:TestPythonDONode` (node class: `ctx.exports` is off).
- ADR-python-do-node is now ADR-059 (`docs/design/adr/059-python-do-node.md`),
  with its row in the ADR README after 057.
- Tests run after the merge:
  - `make lint`: pass
  - `make changes-check`: ok
  - `make test`: pass
  - Lima `twd-dev` (Landlock, private `~/pydo425`, removed afterwards):
    `go test -run "TestPythonDONode|TestPythonWorkerSandboxed|TestPythonRPC|TestPythonWorkflow" ./hostd/`
    pass; `go test -run "Python|Generate" ./hostd/gen/ ./hostd/bundle/` pass
  - vz: `go test -tags e2evm -run TestE2EVMPython ./e2e/vm`: pass
    (`TestE2EVMPythonDONode`, `TestE2EVMPython`, `TestE2EVMPythonWorkflows`)
