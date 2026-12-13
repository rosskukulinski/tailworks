Last update: 2026-12-12 19:10 PT. Template README fixes (#874, docs rows) and npm package READMEs (#876).

## What changed

#874 (all rows but the `tw dev --once` code fix, which is PR prelaunch-templates-devonce):
- refund-approval README: a `tw dev` path first (verified: POST answers
  `{"id":"wf_…","approve":"tw approve <app> wf_…"}`, the list shows
  "waiting for approval"). `tw dev` grants no `cap/approve`, so approving
  is shown with a deployment; `tw approve` doesn't reach a `tw dev` run.
  Dropped the stale `refunds`/APP_NAME bullet.
- agent README: plain-DO mode only for egress as the workload node.
- pi-agent README: `tw dev` and local curls first (verified: 47×19 → "893",
  word_count: 4, transcript, named assistant), then `tw deploy`.
- One sentence about `npm install` in every workerd template README;
  triage-desk no longer runs `npm install` before `tw dev`. node-workflow
  (needs npm install) and python (no npm) keep their own text.
- mcp: `tag:tw-agent-support-agent` (post-init) in README and jsonc.
- lock: `http://<lock workload>` in tailworks.jsonc and src/client.ts.
- node-workflow: under `tw dev` the run completes with `peer_not_visible`
  tool results (verified).
- docs/README.md comma; `python` in the create-tailworks README,
  package.json description and bin usage comment.

#876: tailworks README (microVM via `@tailworks/vm-<os>-<arch>`, Windows
unsupported), create-tailworks README (dev/deploy lines, platforms, absolute
templates link), tailnet README (needs the `tw` CLI, platforms).

## Tests

- `make lint`: ok. `make templates-typecheck`: ok. `make npm-cli-test`: ok.
- `make test`: one failure, `hostd:TestPublicIngress` (connection refused
  on the ingress port, unrelated to these files); `go test -race ./hostd
  -run 'TestPublicIngress$'` passes on rerun.
- Manual `tw dev` runs of refund-approval, pi-agent, node-workflow.
