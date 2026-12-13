Last update: 2026-12-12 PT. Node runtime path crons (#973) built and tested.

# Node runtime: cron triggers (#973)

## What's built

- `tailworks.jsonc` `node.crons: [{path, schedule}]` (Vercel-style path
  crons) for `"runtime": "node"` apps. `hostd/bundle/nodecron.go` validates
  them: the workerd limits (10, valid expressions), a schedule at most once
  (a run is keyed by its schedule), and an absolute path with an optional
  query (no `#`, `\`, spaces or control characters, ≤ 512 bytes). The
  schedules become `App.Crons`, so `hostd/cron.go`'s scheduler (lease rule,
  once per minute, no overlap, timeout, drain, hand-over across a move) runs
  them unchanged.
- `hostd/nodecron.go`: delivery is `GET <path>` over the app's private
  transport with `User-Agent: tailworks-cron/1` and a signed `x-tw-caller`
  with `kind: "cron"`, `cron: {schedule, path, scheduledTime}` and no caller.
  A 2xx is `ok`; anything else is `exception` with the status and the first
  1 KiB of the body (redacted). The run lasts until the body ends; the
  timeout cancels the request. Spans as for workerd runs (`crontrace.go`).
- mgmt `BundleCrons` returns a Node bundle's `node.crons` schedules
  (`mgmt/nodecron.go`, hostd's validator), so a bad entry fails at upload
  with `400 bad_bundle` and the FuzzBundleReaders oracle (mgmt crons ==
  hostd crons) holds.
- `@tailworks/node`: `getCron(req)` / `verifyCron(header)`. `verifyCaller` /
  `requireCaller` still require `caller.nodeId`, so a cron header is never
  taken for a tailnet caller.
- A Node bundle with `wrangler.jsonc` `triggers.crons` is still refused;
  the error now points at `node.crons`.
- Docs: `docs/cron-triggers.md#node-runtime-path-crons`, `docs/node-tier.md`
  "Cron triggers", COMPAT rows, `schema/tailworks.schema.json`, SDK README,
  `changes/node-cron-973.md`.

## Decisions

- Config lives in `tailworks.jsonc` `node`, not `wrangler.jsonc`: a Node app
  isn't a wrangler project, and `triggers.crons` there would suggest a
  `scheduled()` handler.
- Cron requests carry no caller identity. Making them look like the
  workload's own node would let a cron run pass caller-based checks that
  were written for tailnet peers.

## Tests

- `go test ./hostd/bundle -run 'Cron|Node'`: pass (`TestParseNodeCrons`,
  `TestParseCronsNodeRuntime`).
- `go test ./mgmt -run TestBundleCronsNode`: pass.
- `go test ./hostd -run TestNodeCron` (real node, nodeprobe fixture): pass:
  ok path, a 500 path reported as `exception`, an undeclared schedule
  refused, a tailnet GET of the cron path refused by `getCron`.
- `npm test -w @tailworks/node`: 11/11 pass (new `test/cron.test.js`).
- `make lint`: pass (after merging origin/master).
- `make test`: pass except `hostd:TestFenceClosesOpenWebSockets` once under
  full-suite load ("not closed within 10 s of the revoke"); it passed 3/3
  on rerun (`go test ./hostd -run TestFenceClosesOpenWebSockets -count=3`).
  Not touched by this branch; same flake as #653/#799.
- `make fuzz FUZZ=FuzzBundleReaders FUZZ_TIME=60s` (strict): pass, 243k execs.
- `make test-node`: pass (SDK 11/11, TestNodeTier, TestNodeWorkflow,
  TestNodeTierSharedHostRefused).
