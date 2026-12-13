Last update: 2026-12-13. `make lint` staticchecks the build-tagged files with their tags, and the six findings that showed up are fixed; `make test` runs the untagged tests under `e2e/` (issue #1100).

# fix-staticcheck-tags-1100

Issue #1100 (bug, audit-2026-12): `make lint` ran staticcheck through
`scripts/staticcheck.sh`, which listed packages with `go list ./...` and
passed no build tags. No file behind a build tag was ever staticchecked: the
e2e suites (`e2emultimgmt`, …) and the test hooks (`twtestpanic`, …). From
the issue's comment: `make test` never ran `e2e/multimgmt`'s untagged unit
tests, though `i3oracle_test.go` says it does.

## What changed

- `scripts/staticcheck.sh`: a second pass for the tagged files.
  - Tags: every name in a `//go:build` line (of the files
    `git ls-files -co --exclude-standard` lists, as `make lint`'s gofmt
    check) that isn't a GOOS or a GOARCH (`go tool dist list`) or one of
    Go's own (`unix`, `cgo`, `gc`, `gccgo`, `ignore`, `go1.N`,
    `goexperiment.*`). There's no list to keep up to date: a new tag is
    checked from its first commit (shown below with a made-up tag). Today
    that's 31 tags in 36 packages.
  - Packages: only those with a tagged file, kept only if
    `go list -tags <all> ./...` lists them (so `testdata`, `tools/` and
    other modules drop out), and split per OS like the first pass: both OSes
    with `-matrix`, a one-OS package for its OS alone (shown below with a
    linux-only tag).
  - One staticcheck run with all the tags set at once, not one run per
    tag. Within a package that's the union of its own tags, which is how
    the suites build (`e2emultimgmt e2ereal`, `e2edataplane
    e2edataplanevm`). It holds while no two tags pick rival versions of the
    same code; none do, and the script's header says so. A file behind a
    negated tag (`!twtestpanic`) is checked by the first pass.
  - A finding from the tagged pass is marked `[darwin_tags,linux_tags]`.
  - Both passes run before the script fails, so the first pass's findings
    don't hide the second's.
- The findings it showed, fixed (all in tagged `_test.go` files):
  - `e2e/multimgmt/chaos_test.go`: `callAnyTrace` returned its error before
    the trace (ST1008). The error is now the last result; its three callers
    follow.
  - `e2e/multimgmt/harness_test.go`: `setecDelete` was unused (U1000).
    Removed.
  - `e2e/upgrade/env_test.go`: `env.hostWorkloads` was unused (U1000), a
    copy of e2e/placement's. Removed, with the `context` and `net` imports
    only it used.
  - `e2e/dataplane/containers_test.go`: `burst`'s `res.src` field was
    unused (U1000). Removed.
  - `e2e/mbp/mbp_test.go`: the tar step's stdout was assigned and never
    read (SA4006). Now `_`.
  - `e2e/headscale/stockclient_test.go`: `stockClient.get` overwrote a
    `tailscale status` error before using it (SA4006), so a run whose status
    call failed said "not in the client's netmap". It now reports
    `tailscale status: <error>`. Control flow is unchanged.
- `Makefile`:
  - `test-go`: a line of its own, `go test -race -count=1 ./e2e/...` (with
    `GO_TEST_SKIP`). Without a build tag only the suites' own unit tests
    are there: `TestMMI3Check` and `TestMMCrashed` (e2e/multimgmt, in
    memory: fixture keys and fixture logs), and e2e/compat's report tests,
    which `make lint` also runs. A separate line, so the long package list
    above it isn't edited (AGENTS.md rule 3).
  - The `staticcheck` target's comment mentions the tagged pass.

## Why one run with every tag

A prototype ran one staticcheck per package tag set (30 runs). Both ways
reported the same six findings. The tagged pass alone, on this Mac (load 9
to 14 from other agents), each first run measured once, the per-set runs
first:

| | first run | cached |
| --- | --- | --- |
| one run per tag set (30 runs) | 63 s | 13 s |
| one run, all tags | 22 s | 0.7 s |

Each staticcheck run costs about half a second even when everything is
cached, which is what 30 runs add up to.

## What it adds to `make lint`

The whole staticcheck step, old script against new (`make lint` runs it
once):

| | before | after |
| --- | --- | --- |
| cache warm (3 runs each) | 1.4 s | 2.7 to 2.8 s |
| staticcheck cache empty, Go build cache warm | 10.6 s (85 s CPU) | 15.8 s (115 s CPU) |
| first run after this lands (first pass cached) | | 6.4 s |

CI's lint job restores staticcheck's cache from the newest master run, so
after the first master run with this change a PR pays the warm cost plus
whatever it changed.

## Commands and results

- `sh scripts/staticcheck.sh bin/lint/staticcheck` before the fixes (on
  master 342438f5 plus the new script): the first pass clean, the tagged
  pass the six findings above, nothing else.
- Building each touched suite with its tags: `go vet -tags 'e2edataplane
  e2edataplanevm' ./e2e/dataplane/` (also `GOOS=linux`, and `-tags
  e2edataplane`), `-tags e2eheadscale ./e2e/headscale/`, `-tags e2embp
  ./e2e/mbp/`, `-tags e2emultimgmt ./e2e/multimgmt/`, `-tags 'e2emultimgmt
  e2ereal' ./e2e/multimgmt/`, `./e2e/multimgmt/` (no tag), `-tags
  e2eupgrade ./e2e/upgrade/`: all clean.
- `make e2e-mixed-client` (Docker, Headscale v0.29.7, stock client
  v1.106.4), which runs `stockClient.get`, the one function whose
  behaviour changed: PASS, `TestMixedClient` 10.9 s.
- Portability: the script under `dash` (CI's `/bin/sh`) and bash gives the
  same output; its awk program gives the same 171 lines under mawk 1.3.4
  (in `ubuntu:24.04`, CI's awk) and macOS awk.
- Negative checks (each removed again):
  - `func lintProbe() {}` added to `e2e/multi/multi_test.go`
    (`//go:build e2emulti`): `make lint` fails at
    staticcheck with `e2e/multi/multi_test.go:281:6: func lintProbe is
    unused [darwin_tags,linux_tags] (U1000)`.
  - A new, untracked package `e2e/probe1100` behind `//go:build
    e2eprobe1100` (a tag nothing else uses) with an unused function: the
    script reports it (U1000). Behind `e2eprobe1100 && linux` it's checked
    by the linux-only run instead.
- `make lint` on the final merge of master (abbe9319): passes, 1 min 34 s
  (load 14 to 17).
- `make test` on 661fe49f, before that merge: passes in 5 min 42 s: 78 Go
  packages ok (among them hostd's `twtestpanic` run, e2e/compat and
  e2e/multimgmt from the new line), the JS tests 113 of 113.
- `make test` on the final merge (abbe9319): passes in 5 min 15 s, the
  same 78 Go packages ok and the JS tests 113 of 113.

Not run:

- `make e2e-multimgmt`, `e2e-dataplane` (and its microVM variant),
  `e2e-upgrade`, `e2e-mbp`: their changes are a signature
  (`callAnyTrace`'s results reordered) or dead code (an unused function,
  method, field or value removed), which the `go vet` runs above build.
  `e2e-mbp` needs a second Mac on a real tailnet.
- The rest of `make e2e-headscale`: `e2e-mixed-client` runs the changed
  function.

## Found, not fixed

- `make lint`'s `go vet -tags` lines are a hand-kept list, and it misses
  five tagged packages: `e2e/coldid` (`e2e`, `e2ereal`), `e2e/regrate`
  (`e2ereal`), `internal/acmecache` (`twtestacme`), `hostd/vm`
  (`pysnapbench`) and `mgmt` (`mm_h10_test.go`, `e2emultimgmt`). They vet
  clean today (`go vet -tags 'e2e e2ereal' ./e2e/coldid/`, `-tags e2ereal
  ./e2e/regrate/`, `-tags twtestacme ./internal/acmecache/`, `-tags
  pysnapbench ./hostd/vm/` on darwin and linux, `-tags e2emultimgmt
  ./mgmt/`), but nothing keeps a new tag vetted, though ci.yml's header
  says lint vets every build tag. The tag collection here could drive vet
  too.
- `mgmtpg.FakeSetec.Delete` (e2e/internal/mgmtpg) has no caller now that
  `setecDelete` is gone. It's exported, so staticcheck doesn't report it.
