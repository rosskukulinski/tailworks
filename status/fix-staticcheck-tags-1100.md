Last update: 2026-12-13. `make lint` staticchecks and vets the build-tagged files with their tags, from one tag collection (`scripts/buildtags.sh`), and vets linux and darwin on any host; the six staticcheck findings are fixed; `make test` runs the untagged tests under `e2e/` (issue #1100).

# fix-staticcheck-tags-1100

Issue #1100 (bug, audit-2026-12): `make lint` ran staticcheck through
`scripts/staticcheck.sh`, which listed packages with `go list ./...` and
passed no build tags. No file behind a build tag was ever staticchecked: the
e2e suites (`e2emultimgmt`, …) and the test hooks (`twtestpanic`, …). From
the issue's comment: `make test` never ran `e2e/multimgmt`'s untagged unit
tests, though `i3oracle_test.go` says it does.

The review of PR #1105 added: drive `go vet` from the same tag collection
(lint's hand-kept `go vet -tags` list missed five tagged packages), keep
vetting linux-only code with `GOOS=linux`, and remove
`mgmtpg.FakeSetec.Delete`, which nothing calls any more.

## What changed

- `scripts/buildtags.sh` (new): the tag collection both scripts use.
  - For each package with a tagged file, each set of tags its files ask
    for: the names a `//go:build` line doesn't negate (`e2emultimgmt &&
    e2ereal` is one set; `!twtestpanic` alone builds without tags), other
    than a GOOS or a GOARCH (`go tool dist list`) or one of Go's own
    (`unix`, `cgo`, `gc`, `gccgo`, `ignore`, `go1.N`, `goexperiment.*`).
  - The files are those `git ls-files -co --exclude-standard` lists (as
    `make lint`'s gofmt check), without the ones go doesn't build as this
    module's: `testdata`, `_` and `.` directories, other modules (`tools/`).
  - No list to keep up to date: a new tag is picked up from its first
    commit (shown below). Today: 41 sets, 31 tags, 36 packages.
- `scripts/staticcheck.sh`: a second pass for the tagged files.
  - Tags and packages from `scripts/buildtags.sh`. The packages are split
    per OS like the first pass (`go list -e` of those packages, keeping the
    ones with files for that OS): both OSes with `-matrix`, a one-OS
    package for its OS alone (shown below with a linux-only tag).
  - One staticcheck run with all the tags set at once, not one run per
    tag. Within a package that's the union of its own tags, which is how
    the suites build (`e2emultimgmt e2ereal`, `e2edataplane
    e2edataplanevm`). It holds while no two tags pick rival versions of the
    same code; none do, and the script's header says so. A file behind a
    negated tag (`!twtestpanic`) is checked by the first pass.
  - A finding from the tagged pass is marked `[darwin_tags,linux_tags]`.
  - Both passes run before the script fails, so the first pass's findings
    don't hide the second's.
- `scripts/vet.sh` (new, `make vet`): replaces `make lint`'s `go vet ./...`
  and its 37 hand-kept `go vet` lines.
  - Every package, for linux and for darwin, on any host. The host's OS
    builds with cgo, as a plain `go vet` does; the other one is a cross
    build without cgo, so `cmd/tw-vz` (Virtualization.framework, cgo) is
    left out of that one. A Mac vets the linux-only code (the list did that
    for five trees), and CI vets the darwin-only code (the list did that
    for two suites).
  - Then each package's tag sets from `scripts/buildtags.sh`, for both
    OSes, the packages that have files there. The sets share a `go vet`
    run when the run's tags give each of its packages exactly one of its
    own sets: largest sets first, 41 sets in 3 runs per OS. So each set is
    still vetted on its own: `e2e/multimgmt` with `e2emultimgmt` (`make
    e2e-multimgmt`) and with `e2emultimgmt e2ereal` (`make e2e-mm-svc`),
    `e2e/container` with `e2econtainer` and with `e2eimages`,
    `e2e/dataplane` with and without `e2edataplanevm`, `e2e/coldid`'s three.
  - That covers each package and tag set of the list's lines but one
    (checked line by line against the old Makefile), plus the five
    packages it missed: `e2e/coldid` (`e2e`, `e2ereal`), `e2e/regrate`
    (`e2ereal`), `internal/acmecache` (`twtestacme`), `hostd/vm`
    (`pysnapbench`), `mgmt` (`mm_h10_test.go`, `e2emultimgmt`). They vet
    clean; nothing to fix.
  - The one left out isn't derivable from the `//go:build` lines:
    `-tags twtestclock ./cmd/tw-hostd/...`. `twtestclock` only adds an
    `init` to `internal/wallclock`, which is vetted with the tag, so
    `cmd/tw-hostd`'s own files vet the same with or without it.
  - A failing run says which it was (`GOOS=… go vet -tags …`), since the
    script's commands aren't echoed the way the Makefile lines were.
- `Makefile`: a `vet` target; `lint` runs it where `go vet ./...` was, and
  the hand-kept lines are gone. The `staticcheck` target's comment mentions
  the tagged pass.
- `.github/workflows/ci.yml`: the header's lint line names go vet and
  staticcheck (linux and darwin, every build tag) and govulncheck.
- The staticcheck findings, fixed (all in tagged `_test.go` files):
  - `e2e/multimgmt/chaos_test.go`: `callAnyTrace` returned its error before
    the trace (ST1008). The error is now the last result; its three callers
    follow.
  - `e2e/multimgmt/harness_test.go`: `setecDelete` was unused (U1000).
    Removed, and with it `mgmtpg.FakeSetec.Delete`
    (`e2e/internal/mgmtpg/setec.go`), its only callee: no other Go code,
    script or doc calls it (`git grep`). Exported, it wasn't reported
    itself. The fake's `/api/delete` endpoint and `DeletePrefix` stay.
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
- `Makefile` `test-go`: a line of its own, `go test -race -count=1
  ./e2e/...` (with `GO_TEST_SKIP`). Without a build tag only the suites'
  own unit tests are there: `TestMMI3Check` and `TestMMCrashed`
  (e2e/multimgmt, in memory: fixture keys and fixture logs), and
  e2e/compat's report tests, which `make lint` also runs. A separate line,
  so the long package list above it isn't edited (AGENTS.md rule 3).

## Why one staticcheck run with every tag

A prototype ran one staticcheck per package tag set (30 runs). Both ways
reported the same six findings. The tagged pass alone, on this Mac (load 9
to 14 from other agents), each first run measured once, the per-set runs
first:

| | first run | cached |
| --- | --- | --- |
| one run per tag set (30 runs) | 63 s | 13 s |
| one run, all tags | 22 s | 0.7 s |

Each staticcheck run costs about half a second even when everything is
cached, which is what 30 runs add up to. `go vet` groups its sets instead
(above) because vetting a package with only one of its sets checks that
the set's files compile without the others, which the list did and the
suites need.

## What it adds to `make lint`

The staticcheck step, old script against new (`make lint` runs it once):

| | before | after |
| --- | --- | --- |
| cache warm (3 runs each) | 1.4 s | 2.7 to 2.8 s |
| staticcheck cache empty, Go build cache warm | 10.6 s (85 s CPU) | 15.8 s (115 s CPU) |
| first run after this lands (first pass cached) | | 6.4 s |

The vet step: before, `go vet ./...` and the 37 hand-kept lines; after,
`scripts/vet.sh`. On this Mac (18 cores), the cold runs at load 7 to 23:

| | before | after |
| --- | --- | --- |
| Go build cache warm (2 to 3 runs each, load 5 to 7) | 7.7 to 7.9 s | 3.4 to 3.5 s |
| Go build cache empty | 136 s (812 s CPU), 3.0 GiB of cache | 65 s (578 s CPU), 3.4 GiB |
| first run after this lands (a cache the old lines filled) | | 32 s (228 s CPU), cache 3.0 to 3.8 GiB |

Warm, vet saves about 4.4 s: 8 `go vet` runs instead of 38. The first run
after this lands compiles what the old lines never built: the other OS for
every package (darwin on CI, linux on a Mac) and the packages that import a
test-hook package (`twtestclock`, `twtestpanic`) built with the hook in
the grouped runs. CI's lint job restores its caches from the newest master
run and saves only the entries a run used, so after the first master run
with this change a PR pays the warm cost plus whatever it changed.

## Commands and results

- `sh scripts/staticcheck.sh bin/lint/staticcheck` before the fixes (on
  master 342438f5 plus the new script): the first pass clean, the tagged
  pass the six findings above, nothing else.
- Building each touched suite with its tags: `go vet -tags 'e2edataplane
  e2edataplanevm' ./e2e/dataplane/` (also `GOOS=linux`, and `-tags
  e2edataplane`), `-tags e2eheadscale ./e2e/headscale/`, `-tags e2embp
  ./e2e/mbp/`, `-tags e2emultimgmt ./e2e/multimgmt/` (also `GOOS=linux`),
  `-tags 'e2emultimgmt e2ereal' ./e2e/multimgmt/`, `./e2e/multimgmt/` (no
  tag), `-tags e2eupgrade ./e2e/upgrade/`, and after removing
  `FakeSetec.Delete`, `./e2e/internal/mgmtpg/`: all clean.
- `make e2e-mixed-client` (Docker, Headscale v0.29.7, stock client
  v1.106.4), which runs `stockClient.get`, the one function whose
  behaviour changed: PASS, `TestMixedClient` 10.9 s.
- `sh scripts/vet.sh` on this Mac: passes. On linux (a VM,
  Go 1.27.5 linux/arm64, cgo on as on CI, darwin as the cross build):
  passes (1 min 35 s on its partly cold cache, 8 CPUs).
- Portability, in `ubuntu:24.04` (`dash` as `/bin/sh`, mawk 1.3.4, GNU
  grep, sort and xargs, as on CI) against macOS:
  - `scripts/buildtags.sh` on this tree (with stand-ins for `go list -m`,
    `go tool dist list` and `git ls-files` that print this Mac's output):
    the same 41 lines.
  - `scripts/vet.sh` with a stand-in `go` that echoes each `go vet`: the
    same 8 runs.
  - The earlier inline awk of `scripts/staticcheck.sh`: the same 171 lines
    under mawk and macOS awk, and the script the same under `dash` and bash.
- Negative checks (each removed again):
  - `func lintProbe() {}` added to `e2e/multi/multi_test.go`
    (`//go:build e2emulti`): `make lint` fails at staticcheck with
    `e2e/multi/multi_test.go:281:6: func lintProbe is unused
    [darwin_tags,linux_tags] (U1000)`.
  - A new, untracked package `e2e/probe1100` behind `//go:build
    e2eprobe1100` (a tag nothing else uses) with an unused function:
    staticcheck reports it (U1000). Behind `e2eprobe1100 && linux` it's
    checked by the linux-only run instead.
  - A new file `e2e/regrate/lintprobe_test.go` (`//go:build e2ereal`)
    passing a `sync.Mutex` by value, which only vet reports: `make
    staticcheck` passes and the old 38 vet commands pass (e2e/regrate was
    one of the five they missed), and `make lint` fails at vet, for both
    OSes: `e2e/regrate/lintprobe_test.go:12:12: call of lintProbe copies
    lock value: sync.Mutex` and `...:15:19: lintProbe passes lock by value:
    sync.Mutex`, then `scripts/vet.sh: that was GOOS=linux go vet -tags
    'e2e,e2ereal,…'` (and the same for darwin), `make: *** [lint] Error 2`.
  - The same file in a new package behind `//go:build e2eprobe1100 &&
    linux`: `make vet` fails with the same two findings, from the linux run
    only.
- `make lint` on the final merge of master c02f6563 (762a9eec): passes,
  76 s (load 13 to 16; master's new hostd code, a `twtestpanic` package,
  had to be recompiled and analysed again).
- `make lint` on the merge before it, master 57e67d4c (8bf25bac, which
  brought a change to the tagged e2e/twupgrade suite): passes, 20.0 s on
  the first run after the merge and 13.2 to 13.3 s on reruns (load 7 to
  8). The previous Makefile (`go vet ./...` and the 37 lines) on the same
  tree: 17.2 to 18.4 s.
- Earlier, `make lint` on the merge of master abbe9319: passes, 1 min 34 s
  (load 14 to 17).
- `make test` on 762a9eec: passes in 4 min 34 s (load 16 to 28): 78 Go
  packages ok (among them hostd's `twtestpanic` run, and e2e/compat and
  e2e/multimgmt from the new line), the JS tests 113 of 113. The same on
  8bf25bac (4 min 4 s), abbe9319 (5 min 15 s) and 661fe49f (5 min 42 s).

Not run:

- `make e2e-multimgmt`, `e2e-dataplane` (and its microVM variant),
  `e2e-upgrade`, `e2e-mbp`: their changes are a signature
  (`callAnyTrace`'s results reordered) or dead code (an unused function,
  method, field or value removed), which the `go vet` runs above build.
  `e2e-mbp` needs a second Mac on a real tailnet.
- The rest of `make e2e-headscale`: `e2e-mixed-client` runs the changed
  function.

## Found, not fixed

- Nothing open from this branch. Two limits, both in the scripts' headers:
  staticcheck's single tagged run needs the tagged files to build together,
  and a grouped `go vet` run gives a package's imports the run's other
  tags (`twtestpanic` builds hostd's hook into everything in that run).
  Both hold while a tag only adds code, as every tag does today.
