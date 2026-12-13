Last update: 2026-12-12 PT. Fuzzing infrastructure from the December 2026 audit (issues #933 and #935): `make fuzz`, `make fuzz-cover`, the nightly `fuzz` job.

## What's built

- `scripts/fuzz.sh` (`make fuzz`): discovers every `func Fuzz*` (`git grep -l
  --untracked '^func Fuzz'` for the packages, `go test -list '^Fuzz'` for the
  targets in each), sorts them, takes this shard's slice (`FUZZ_SHARDS`,
  `FUZZ_SHARD`) and runs each as `TW_FUZZ_STRICT=1 go test -run '^$' -fuzz
  '^<Fuzz>$' -fuzztime=$FUZZ_TIME -fuzzminimizetime=10s -parallel 4`
  (`FUZZ_TIME` default 15s; `FUZZ_RACE=1` adds `-race`; `FUZZ=<names>` picks
  targets; `FUZZ_LIST=1` prints the slice). A crash's new input under
  `testdata/fuzz/<Fuzz>/` is detected by a before/after listing, copied to
  `fuzz-artifacts/` with every target's log and `summary.md`, and reported
  with its `go test -run` replay line; the script exits 1 after all targets
  ran. Strict mode is the default (`TW_FUZZ_STRICT` unset → 1; set but empty →
  lenient). Skip list in the script, one line per target with the issue:
  `hostd/bundle FuzzStripJSONC #922` (FZ-02: the strict differential fails on
  three committed seeds until the parsers are unified). Naming a skipped
  target in `FUZZ=` runs it anyway.
- `scripts/fuzz-cover.sh` (`make fuzz-cover [FUZZ=<names>]`): copies the
  engine's corpus from `$(go env GOCACHE)/fuzz/<module>/<pkg>/<Fuzz>/` into
  the package's `testdata/fuzz/<Fuzz>/` (only files not already there), runs
  `go test -count=1 -run '^<Fuzz>$' -coverprofile`, removes exactly what it
  added (and the directories it created), and prints `go tool cover -func`
  for the package: functions the corpus reached (`<` under `FUZZ_COVER_MIN`,
  default 90), a count of unreached ones (`FUZZ_COVER_ALL=1` lists them), the
  total. `FUZZ_COVERPKG` passes `-coverpkg` for a differential harness that
  lives apart from the code it exercises.
- `scripts/fuzz-issue.sh <dir>`: after a failed slice, opens or comments on
  the one `security` issue "nightly fuzz found a crash" from the shards'
  `summary.md` files (modelled on `scripts/v8-check.sh`; never auto-closed,
  since a green night does not show a crash is gone). `FUZZ_ISSUE_DRY=1`
  prints the body.
- `.github/workflows/nightly.yml`: job `fuzz` (matrix of 3 shards,
  `make fuzz FUZZ_TIME=120s FUZZ_SHARDS=3 FUZZ_SHARD=<i>`, 60 min timeout,
  `actions/cache` on `~/.cache/go-build/fuzz` keyed `fuzz-corpus-<shard>-<run
  id>` with a prefix restore, `fuzz-crashes-<shard>` artifact on failure) and
  job `fuzz-report` (`needs: [fuzz]`, runs when a shard failed, downloads the
  artifacts and runs `scripts/fuzz-issue.sh`; `issues: write`). Not in
  `report`'s needs, as the design says: the issue is the signal.
- Makefile: `fuzz` and `fuzz-cover` targets (own `.PHONY` lines, between
  `test-sdk` and `test-images`). `fuzz` has no `deps` prerequisite: all 31
  harnesses compile and run without node_modules or the JS builds (checked
  in a clean worktree).
- `.gitignore`: `fuzz-artifacts/`.
- Docs: `docs/testing.md` "Fuzzing tailworks itself" (conventions,
  `TW_FUZZ_STRICT`, the three scripts, the nightly job), a "Fuzzing" section
  in CONTRIBUTING.md, one row in AGENTS.md's extra-suites table, and
  `security/AUDIT.md`'s infrastructure bullet now names what exists.

Not built, on purpose: ClusterFuzzLite (#934 is `needs-decision`).

## Decisions

- The crash input stays where Go wrote it (`<pkg>/testdata/fuzz/<Fuzz>/`,
  untracked) and is copied to `fuzz-artifacts/`, rather than moved: that is
  Go's convention (the seed run fails until the bug is fixed), the replay
  line works as printed, and `git status` shows it. The summary says not to
  commit it before the fix.
- One `fuzz-report` job files the issue, not each shard: three shards
  finishing close together would otherwise race to create three issues.
- The nightly job is red when a slice finds a crash (the artifact uploads on
  `failure()`), and the issue is filed as well. The design's "job stays
  green" applied to v8-check, where being behind is not a failure; a crash
  is.
- `FUZZ_TIME` default 15s, not the design's 30s: 31 targets × 30s plus the
  instrumented builds is well over the ~10 min a local run should take.

## Commands run and results

- `FUZZ_SHARDS=3 FUZZ_SHARD=1 FUZZ_LIST=1 sh scripts/fuzz.sh`: 10 of 31
  targets listed (indices 1, 4, …, 28), exit 0.
- `FUZZ='FuzzCanonicalPath FuzzStripJSONC' FUZZ_TIME=3s sh scripts/fuzz.sh`:
  `FAIL hostd/bundle FuzzStripJSONC (no new input: its seed corpus fails)`
  (the known FZ-02 seeds, run because it was named explicitly),
  `PASS internal/publicspec FuzzCanonicalPath (3s, 921771 execs)`, exit 1.
- Crash path, with a throwaway `internal/fuzztmp/fuzz_tmp_test.go` that fails
  on `len(s) > 3 && s[0] == 'x'` (deleted afterwards): the engine found
  `"x000"` in about a second; the summary showed `new input:
  internal/fuzztmp/testdata/fuzz/FuzzTmpCrash/1de061fa29cfbb3d`, the copy
  landed under `fuzz-artifacts/internal/fuzztmp/testdata/fuzz/…`, and the
  printed replay line `TW_FUZZ_STRICT=1 go test -run
  '^FuzzTmpCrash/1de061fa29cfbb3d$' ./internal/fuzztmp/` reproduced the
  failure. `FUZZ_ISSUE_DRY=1 sh scripts/fuzz-issue.sh fuzz-artifacts`
  rendered the issue body with that summary and the replay line.
- `FUZZ='FuzzCanonicalPath FuzzIntersect' sh scripts/fuzz-cover.sh` (42 s):

  ```
  == FuzzIntersect ./internal/caps/  corpus: 598 cached + 0 committed inputs (plus f.Add seeds); seed run: pass
       100.0%  Intersect                    internal/caps/caps.go:40:
       100.0%  dropSubsumed                 internal/caps/caps.go:91:
     <  72.7%  sameShapeNarrows             internal/caps/caps.go:120:
       100.0%  decode                       internal/caps/caps.go:172:
       100.0%  containsRaw                  internal/caps/caps.go:178:
       100.0%  jsonEqual                    internal/caps/caps.go:187:
     <  83.0%  intersect                    internal/caps/caps.go:194:
     total (statements): 87.5%   (< marks functions under 90%)
  == FuzzCanonicalPath ./internal/publicspec/  corpus: 231 cached + 2 committed inputs (plus f.Add seeds); seed run: pass
     <  60.0%  Match                        internal/publicspec/publicspec.go:277:
     <  75.0%  MatchAny                     internal/publicspec/publicspec.go:288:
       100.0%  hasControl                   internal/publicspec/publicspec.go:301:
       100.0%  CanonicalPath                internal/publicspec/publicspec.go:316:
     9 function(s) not reached by this target (FUZZ_COVER_ALL=1 lists them)
     total (statements): 24.0%   (< marks functions under 90%)
  ```

  Afterwards `internal/publicspec/testdata/fuzz/FuzzCanonicalPath` held its
  2 committed files only and `internal/caps/testdata` did not exist (the
  script created and removed it).
- `ruby -ryaml -e 'YAML.load_file(…)' .github/workflows/nightly.yml`: parses;
  jobs `suite compat-tables test-pg v8-check fuzz fuzz-report report`.
  (`actionlint` is not installed here and PyYAML is not in this python;
  running actionlint through `go run …@version` was refused by the
  permission system, so the workflow has only been parsed, not linted.)
- `sh -n` and `bash -n` on the three scripts: ok.
- `go test -count=1 -run 'CLIReference|DesignDocs|DocsNameRealCommands|DocRefCheck|DocPolicySnippets|Skill' ./cmd/tw/`
  and `go test ./docs/ .`: see below.
- `make fuzz FUZZ_TIME=5s`, first full run (4 min 52 s): 29 passed, 1
  skipped (`FuzzStripJSONC`, #922), 1 failed, exit 1. The failure was not a
  crash: `mgmt FuzzCanonicalizeRaw` stopped 2 s into fuzzing with
  `open $(go env GOCACHE)/fuzz/…/mgmt/FuzzCanonicalizeRaw/0f0626c5c8b0352a:
  no such file or directory`. Its baseline had read 329 cached entries; two
  minutes later the directory held 5 files, the run's own new ones. The run
  crossed the minute at which an hourly cache-trim job on the development
  machine prunes the Go build cache, and the fuzz corpus under it went too
  (`go clean -cache` spares `fuzz/`; a find-by-age trim does not). Not a
  harness or script bug. The script now reports a vanished corpus file as
  such instead of "its seed corpus fails", and the FAIL line says to rerun.
  Local corpora on that machine do not survive the hour; the nightly's
  per-shard cache is not affected.
- `make fuzz FUZZ_TIME=5s`, rerun after that wording fix (3 min 42 s, of
  which 31 × 5 s is fuzzing and the rest the instrumented builds and the
  `go test -list` discovery): exit 0.

  ```
  fuzz: 31 of 31 targets (shard 0 of 1), FUZZ_TIME=5s, -parallel 4, strict (TW_FUZZ_STRICT=1)
  …
  SKIP  hostd/bundle FuzzStripJSONC  (#922 StripJSONC accepts what hujson refuses (FZ-02): the strict differential fails on committed seeds)
  …
  PASS  mgmt FuzzCanonicalizeRaw  (9s, 42378 execs)
  PASS  mgmt FuzzChainHashAgreement  (8s, 26840 execs)
  PASS  netd FuzzStripIdentityHeaders  (8s, 3878 execs)
  PASS  netd/publicip FuzzAllowlistEntry  (6s, 268076 execs)
  PASS  netd/publicip FuzzBlocked  (5s, 1343229 execs)
  PASS  netd/publicip FuzzSpecialName  (6s, 1328952 execs)
  PASS  netd/sbxnet FuzzDNS  (6s, 347992 execs)
  PASS  netd/sbxnet FuzzIntercept  (7s, 32225 execs)
  fuzz: 30 passed, 0 failed, 1 skipped (logs and inputs in fuzz-artifacts/)
  ```

  `git status` afterwards showed no new file under any `testdata/fuzz/`.
- `make lint` (1 min 40 s): exit 0; `check-changes: ok (no upgrade-relevant
  paths changed)`, so no `changes/` fragment; `check-secrets: ok`; the api
  regeneration left the tree unchanged. `make test` was left to CI on the
  PR, as asked: several branches were being built on this machine at once.

## Known gaps and next steps

- The "deliberately failing harness produces the artifact and the issue in
  a `workflow_dispatch` run" check from #933 has not been done: a dispatch
  of nightly.yml on this branch would also run every suite, `v8-check` and
  `compat-tables` (which may push a bot branch). Run it once after the
  merge, or dispatch with the throwaway harness above on a scratch branch.
- Coverage of the first wave against the §2.8 target (≥ 90 % per function
  from the corpus) is to be reviewed quarterly, not here; the two targets
  above show the report shape (`sameShapeNarrows` 72.7 %, `Match` 60 %).
- `FUZZ_RACE=1` weekly shard (design §2.7) is not scheduled; `FUZZ_RACE=1
  make fuzz` works by hand.
