Last update: 2026-12-13. mgmt reads bundle configs through hostd's bounded JSONC reader; a config past the bounds is refused 400 bad_bundle instead of crashing mgmt (issue #1062).

# fix-mgmt-jsonc-bounds-1062

Issue #1062 (security, audit-2026-12; found while fixing #922 in PR #1061):
mgmt parsed a deploy bundle's `tailworks.jsonc` and `wrangler.jsonc` with
`hujson.Standardize` directly, with no bound. hujson's parser recurses once
per nesting level, so a config of a million `[` overflowed the goroutine
stack, a fatal error that Go does not recover, and the mgmt process died at
the deploy (or the dry run). A large flat config cost about 200 times its
size in memory. #1061 gave hostd `bundle.StandardJSON` (refuses a document
over `MaxJSONC`, 1 MiB, or with more than 100000 `[`/`{` bytes, before
hujson parses it); mgmt now goes through it too.

## What changed

- `mgmt/bundle_files.go`: `standardJSON(b)`, which is `bundle.StandardJSON`
  (a function of its own because the readers' `bundle` parameter hides the
  package). Its comment says why mgmt must never hand a bundle file to
  hujson directly.
- Every mgmt site that parsed a bundle config with hujson calls
  `standardJSON` instead, and drops the hujson import:
  - `mgmt/bundle.go`: `ParseTwConfig`, `BundleStateful`, `BundleCrons`,
    `BundleContainers` (`BundleConfig` goes through `ParseTwConfig`);
  - `mgmt/placement_service.go`: `bundlePlacement`;
  - `mgmt/queues.go`: `BundleQueues`;
  - `mgmt/servicebind.go`: `BundleServices`;
  - `mgmt/nodecron.go`: `bundleNodeCrons` (not listed in the issue: it came
    with #973 after the issue was filed);
  - `mgmt/approverspreflight.go`: `BundleWorkflows`. The issue grouped this
    file with the tailnet policy readers, but its one hujson call reads the
    bundle's `wrangler.jsonc` (the deploy preflight's Workflow names), so it
    is tenant input and is changed too.
- Left alone: `mgmt/policy.go` `ParsePolicy`, the one hujson call left in
  mgmt. It parses the tailnet policy that `PolicyCache` fetches from the
  control server (Tailscale or Headscale), which the tailnet's admins write,
  not a bundle file; the issue scopes it out, and a 1 MiB config bound is not
  sized for a policy. Outside mgmt, `internal/policy`, `internal/headscale`
  and `internal/demogrant` also parse the tailnet policy, and the CLI's
  hujson calls (`schema.CheckTw`, `cmd/tw` tag and policy editing) read the
  developer's own local files. None of these is in a deploy bundle.
  (`ParseTwConfig` is also what the CLI uses to read the local
  `tailworks.jsonc`, which is therefore bounded too, as hostd and
  `bundle.UnmarshalJSONC` in the CLI already are.)
- Behaviour: a deploy or dry run whose config is past a bound is refused
  `400 bad_bundle`, with the file and the bound in the message, for example
  `tailworks.jsonc: 1000000 '[' and '{' characters (at most 100000): nested
  too deeply for a config file` or `tailworks.jsonc: 1048577 bytes: a JSONC
  config file is at most 1024 KiB`. Within the bounds nothing changes:
  hujson parses as before (now on a copy, so the files map is no longer
  rewritten in place, which no caller relied on), and the error for a
  syntax error is hujson's line and column as before, plus hostd's hint
  when a `//` comment on the last line lacks a newline.
- Stored bundles: everything that re-reads a deployment's bundle later (host
  drain and re-placement in `hostops.go`, DO failover, rollback, forget,
  `workloadQueues`, `workloadServices`) goes through the same readers, so it
  is bounded too. A new deployment can't store an over-bound config any
  more, since the deploy refuses it.
- Not changed, noted for a follow-up: when a request names its `namespaces`,
  the dry run (`PreflightBundle`) ignores an unreadable `tailworks.jsonc`
  (`BundleConfig`'s error counts only when there are no namespaces) and
  answers 200, while the deploy refuses the same bundle `bad_bundle` (from
  `BundleContainers`). This was already the case for a syntax error. The
  file is never parsed unbounded either way, and `tw` never sends
  `namespaces` (its deploy and dry-run requests in `cmd/tw/app.go`,
  `policyplan.go` and `dev.go` carry the bundle only), so only a direct API
  client sees the difference.

## Tests

- `mgmt/bundle_jsonc_test.go` (new):
  - `TestBundleReadersBoundJSONC`: for `tailworks.jsonc` and
    `wrangler.jsonc`, four inputs past the bounds (a million `[`, 200000
    `[`, 100001 brackets at depth 3, which hujson and encoding/json both
    read, and a valid config padded to `MaxJSONC`+1 bytes). Every mgmt
    reader of the file refuses each with hostd's exact error and the file
    name (`ParseTwConfig`, `BundleConfig`, `BundleContainers`,
    `BundleCrons`, `BundleQueues`, `BundleServices`), calls it unreadable
    (`BundleStateful`), or reads nothing from it (`BundleWorkflows`,
    `bundlePlacement`, `bundleNodeCrons`). The same documents with comments
    and trailing commas, at exactly 100000 brackets, and at exactly
    `MaxJSONC` bytes are read in full by every reader. The configs carry
    something for every reader (node crons, wrangler crons, queues,
    services, Workflows, containers, placement), so a reader still parsing
    past a bound shows it.
  - `TestAPIDeployRefusesUnboundedJSONC`: `POST /v1/deployments` and
    `?dryRun=true` with a `wrangler.jsonc` of 200000 `[` (the issue's done
    condition), a `tailworks.jsonc` of 1,000,000 `[`, and a `tailworks.jsonc`
    one byte over `MaxJSONC`: each is `400 bad_bundle` naming the file and
    the bound. A deploy that names its `namespaces` (so it needs no classes
    from `tailworks.jsonc`) with the million-`[` file is refused the same
    way, because `BundleContainers` still reads the file. Nothing is
    assigned. Then a bundle whose configs have comments and trailing commas
    deploys.
  - `TestOnlyPolicyImportsHujson`: no non-test file in `mgmt/` other than
    `policy.go` imports hujson, so the next bundle reader can't skip the
    bounds (`bundleNodeCrons` shows one can appear after an audit).
- `mgmt/fuzz_bundle_test.go` (`FuzzBundleReaders`): two seeds past the
  bracket bound at depth 3 (one per file), and a new oracle: a config
  `bundle.StandardJSON` refuses, every mgmt reader of that file refuses
  (`BundleServices` and `BundleWorkflows` now run in the harness too). The
  seeds are built with `strings.Repeat` in `f.Add` rather than committed
  under `testdata/fuzz/FuzzBundleReaders/`: the smallest input over the
  bracket bound is about 100 KB, and `go test` runs `f.Add` seeds the same
  way as corpus files.
- Checked that the tests catch the bug: on unpatched master,
  `go test -run TestBundleReadersBoundJSONC ./mgmt/` dies with
  `runtime: goroutine stack exceeds 1000000000-byte limit` / `fatal error:
  stack overflow` in `hujson.parseNext`; and with `standardJSON` switched
  back to an unbounded `hujson.Standardize`, `FuzzBundleReaders` fails on
  both new seeds (`hostd's reader refuses wrangler.jsonc (100005 '[' and '{'
  characters (at most 100000): ...), mgmt reads it` and the same for
  `tailworks.jsonc`).

## Docs and records

- `docs/errors.md` `bad_bundle`: When and Fix name a config that is not
  valid JSONC or is over the config file limits.
- `security/LEDGER.md`: row `H-jsonc-two-parsers` edited in place (it is the
  row that records the bounds): mgmt's unbounded readers, fixed (#1062),
  with the tests.
- `security/audit-2026-12/fuzzing.md` FZ-02: the "no such bound yet (#1062)"
  sentence now records the fix and the two sites found in it.
- `changes/fix-mgmt-jsonc-bounds-1062.md`: `kind: security`, `upgrade: []`
  (`scripts/check-changes.sh`: no upgrade-relevant paths changed).

## Test results

All on this branch, based on origin/master `fa7477a6` (still master when
pushed, so no merge was needed). Go 1.27.5 on macOS/arm64, after `npm ci`
and `make deps` in the worktree. The load average was checked before each
`make test*` run.

- `make lint`: exit 0. The tail:

      go vet -tags e2emultimgmt ./e2e/multimgmt/...
      check-secrets-test: ok (11 fixtures)
      check-secrets: ok

  Earlier in the same run: `check-changes: ok (no upgrade-relevant paths
  changed)`, `No vulnerabilities found.`, staticcheck silent.
  `go run ./internal/catalog/changes validate
  changes/fix-mgmt-jsonc-bounds-1062.md` passes.
- `go test -count=1 ./mgmt/ ./hostd/bundle/ ./cmd/tw/`:

      ok  	github.com/rosskukulinski/tailworks/mgmt	23.325s
      ok  	github.com/rosskukulinski/tailworks/hostd/bundle	0.328s
      ok  	github.com/rosskukulinski/tailworks/cmd/tw	86.371s

- `TW_FUZZ_STRICT=1 go test -count=1 -run 'FuzzBundleReaders|FuzzBundleTar' ./mgmt/`:

      ok  	github.com/rosskukulinski/tailworks/mgmt	0.338s

  With `-v`, the two new seeds run: `--- PASS: FuzzBundleReaders/seed#6`
  and `seed#7`.
- The other non-e2e packages that import mgmt, `go test -count=1
  ./hostd/fakemgmt/ ./security/attacks/ ./internal/mgmtd/ ./internal/inproc/
  ./internal/hostdrun/ ./cmd/tw-mgmt/ ./hostd/hostdtest/`: all `ok`
  (`hostdtest` has no test files).
- `make test-pg` (a throwaway Postgres 17 container in OrbStack; the API
  tests include `TestAPIDeployRefusesUnboundedJSONC`, which passed on the
  Postgres store in 2.15s):

      ok  	github.com/rosskukulinski/tailworks/mgmt	174.388s
      ok  	github.com/rosskukulinski/tailworks/mgmt	130.996s
      make test-pg exit 0

- `make test`: exit 0. 76 Go packages `ok`, no `FAIL`, among them:

      ok  	github.com/rosskukulinski/tailworks/cmd/tw	147.280s
      ok  	github.com/rosskukulinski/tailworks/mgmt	197.450s
      ok  	github.com/rosskukulinski/tailworks/hostd	306.922s
      ok  	github.com/rosskukulinski/tailworks/hostd/bundle	1.688s

  The JS suites' tail: `ℹ tests 3`, `ℹ pass 3`, `ℹ fail 0`.
- After the last test edit (the `namespaces` case), rerun: `go test
  -count=1 ./mgmt/` `ok ... mgmt 23.539s`; the new tests and both fuzz
  targets under `-race` `ok ... mgmt 3.781s`; and
  `TestAPIDeployRefusesUnboundedJSONC` on a throwaway Postgres 17
  (`TW_TEST_API_POSTGRES=1`, `-race`) `--- PASS (6.21s)`.
- Not run: `make e2e-wrangler`. The change swaps the parser call at each
  site and changes nothing else about how bundles or wrangler configs are
  read. `make e2e-multimgmt` isn't needed either, since no path that every
  replica runs changed (as the issue says).
