# imported-env-admission-355

Issue #355: the imported env (`import { env } from "cloudflare:workers"`)
admits a create with the ticket of the invocation being handled.

## Findings

- Why the plain Worker in the issue was admitted while the Agents SDK
  examples weren't: the e2e/compat overlay writes a `tailworks.jsonc`, which
  before #492 made every class node-backed, so the examples needed an
  admission; a project with no `tailworks.jsonc` got `node: false` classes,
  which need none. Since #492 the suite's examples pass because their
  classes are unlisted (no node). With the class listed in
  `tailnet.objects`, `cross-domain` still got `create_not_admitted` on master.
- The Agents SDK caches its namespace map in a WeakMap keyed by the env
  object. For the imported env that is one Proxy for the isolate's life,
  so a namespace bound to the first request's scope would admit nothing on
  later requests. The guarded namespaces therefore read the ticket from the
  scope they are called from (AsyncLocalStorage), not from where they were
  read.

## Change

- `js/packages/tailnet/src/importedenv.ts`: ticket scope (ALS + workerd
  `withEnv`), live until the handler settles.
- `runtime.ts`: `importedEnvScope` around ticketed fetch / cron / queue / service
  binding RPC handlers (object and WorkerEntrypoint forms); one guarded
  imported env per raw env whose admitter reads the calling scope.
- `hostd/gen/importedenv.go`: the tenant main module hands `withEnv` to the
  runtime.

## Tests run

- `node --test test/importedenv.test.js` (8 pass) and the whole
  `@tailworks/tailnet` suite.
- `go test ./hostd/gen -run TestImportedEnvAdmission` (real workerd): pass;
  fails with the `setWithEnv` call removed.
- `TW_COMPAT_ONLY='^ag-' make e2e-compat-dev`: 21/21 PASS.
- `make lint test` (local, after merging origin/master): pass. Fixtures
  `probe` and `pubprobe` now take their raw bindings from the imported env
  at module init; `TestPublicIngress` checks that the imported env creates
  over the tailnet and not from a public request.
- `make templates-typecheck test-sdk`: typecheck passes; test-sdk fails only
  `TestCloudflareAgents/AgentAsMCPClient` and `/SameHostMCP` with the
  Agents SDK 0.35.0 URL policy ("Blocked URL: http://100.64.0.x/mcp ... private
  or local address"). That comes from the Dependabot bump fda64471, not from
  this branch.
- Manual: `cross-domain` unmodified under `tw dev` with `MyAgent` listed in
  `tailnet.objects` with tags: 200 for new agent names (403
  `create_not_admitted` before).
