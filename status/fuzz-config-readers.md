Last update: 2026-12-12 PT. Fuzz harnesses for the config readers (#943, #947, #949, #953): seven files, ten targets, every seed run green, every target fuzzed for 45–60 s clean. Three findings fixed here (one-line tightenings with tests), two filed (#1005, #1006).

# Fuzz harnesses: config readers (branch `fuzz-config-readers`)

Second wave of the December 2026 audit's fuzzing workstream
(`security/audit-2026-12/fuzzing.md`), the four `agent-ready` issues
#943, #947, #949 and #953. Conventions as in the first wave: one
`fuzz_<topic>_test.go` per package, seeds for the valid shapes and the known
edges, an oracle that states a property, and the strict-mode gate (an
oracle miss on a known, filed finding logs by default and fails with
`TW_FUZZ_STRICT=1`). Inputs that reproduce a finding are committed under
`<pkg>/testdata/fuzz/<Fuzz>/`.

## Targets and oracles

| Issue | File | Target | Oracle |
| --- | --- | --- | --- |
| #943 | `mgmt/fuzz_bundle_test.go` | `FuzzBundleReaders` | on a bundle `hostd/bundle.Parse` accepts, mgmt's `BundleConfig`, `BundleStateful`, `BundleCrons`, `BundleContainers` and `BundleQueues` read the same tier, runtime, tags, public spec, classes (tags, TTL, node), state, crons, containers and queues; a reader that shares hostd's validator never refuses what hostd accepts, except where hujson refuses the JSONC (#922, gated); `BundleConfig` is `ParseTwConfig` of the bundle's file |
| #943 | same | `FuzzBundleTar` | every reader survives any bytes; a gzipped bundle reads as its plain form; on a tar `Unpack` accepts, mgmt reads exactly the root-level config files; on a tar `Unpack` refuses, mgmt reads no config (#1005, #1006, gated) |
| #947 | `internal/queuecfg/fuzz_wrangler_test.go` | `FuzzFromWrangler` | an accepted config passes its own `Validate`, round-trips through JSON, names only queues the API's documented rule accepts, keeps every effective setting (defaults included) inside `docs/limits.md`, and its lookups find every entry |
| #947 | same | `FuzzValidName` | `ValidName` is exactly the API's documented rule (`queueName` pattern), re-implemented by hand |
| #947 | `internal/svcbind/fuzz_wrangler_test.go` | `FuzzFromWrangler` | an accepted binding is a name the API can address (JS identifier ≤ 128), targets a documented workload name, passes `ValidEntrypoint`, is unique, is found by `Find`; the list round-trips through JSON |
| #947 | same | `FuzzValidNames` | `ValidEntrypoint` and `ValidMethod` are exactly the documented rules (ADR-053 §6), re-implemented by hand |
| #947 | `internal/compatflags/fuzz_wrangler_test.go` | `FuzzInBundle` | `InBundle` reports exactly `Filter` of the flags the config declares (read independently with hujson), sorted and unique, nothing for a bundle hostd refuses; `IsExperimental` is list membership; `Filter` is idempotent and invents nothing |
| #949 | `internal/auditfmt/fuzz_describe_test.go` | `FuzzDescribe` | on a detail of any JSON shape and every known kind: no panic, deterministic, no Go format error (`%!`), output bounded by the input, and no control, bidi or line-break byte of its own (clean in ⇒ one clean line out); `Plumbing` is membership in `PlumbingKinds`, which is sorted, unique and stable |
| #953 | `internal/d1mig/fuzz_split_test.go` | `FuzzSplit` | every statement is the file's own text, in order; what is left out between them is only separators, whitespace and comments (an independent lexer that knows no quotes or trigger bodies); no statement is empty, untrimmed or comment-only; re-splitting the joined statements gives the same list |
| #953 | `hostd/vm/fuzz_arch_test.go` | `FuzzKernelArch` | returns an architecture or an error, never both; only `amd64`/`arm64`; equals the documented header layout applied by hand (ELF `e_machine` in `EI_DATA` order, `ARM\x64` at 56); deterministic; `CheckArch` accepts the kernel on its own arch only |

On the wording of #943 ("a bundle `Parse` refuses is refused by every
reader"): that can't hold as written, mgmt's readers are partial by design
(none checks the main module or binding names), so the harness asserts the
sound directions: agreement on what hostd accepts, and "a reader that
shares hostd's validator never refuses what hostd accepts".

## Findings

Fixed in this PR (one-line tightenings, each with a unit test and a
committed seed under `testdata/fuzz/`):

- `auditfmt.Describe("create", …)` formatted `namespace` and `name` with
  `%s`, so a record with the field missing or not a string read
  `%!s(<nil>)/%!s(<nil>) tags null for -` in `tw audit` and the console.
  Now `%v`. Seed: `internal/auditfmt/testdata/fuzz/FuzzDescribe/create-format-verbs`.
- `svcbind.FromWrangler` accepted binding names of any length, while the
  API that resolves a binding (`/v1/tenants/{id}/workloads/{workload}/service-bindings/{binding}`)
  caps the name at 128 (`queuecfg` caps its bindings the same way). Now
  capped at 128. Seed: `internal/svcbind/testdata/fuzz/FuzzFromWrangler/binding-129-chars`.
- `d1mig.Split` kept `"--\n\f/*"` as a statement: `onlyComments` knew four
  ASCII whitespace bytes while `flush` trims with `strings.TrimSpace`
  (Unicode), so a form feed (or a no-break space) between two comments
  turned a comment-only chunk into an empty statement sent to D1. Now
  `onlyComments` uses `TrimSpace`'s notion of whitespace. Seed:
  `internal/d1mig/testdata/fuzz/FuzzSplit/formfeed-between-comments`.

Filed (gated in `FuzzBundleTar`; seeds under `mgmt/testdata/fuzz/FuzzBundleTar/`):

- #1005 (Low, `security`, `agent-ready`): mgmt reads `tailworks.jsonc` and
  `wrangler.jsonc` by base name, the shallowest copy anywhere in the tar,
  and skips entries hostd refuses; hostd reads the root entries only and
  refuses the whole tar on an escaping path or a symlink. So mgmt places,
  fences and reads crons from a config hostd never runs.
- #1006 (Low, `bug`, `needs-decision`): the API documents the bundle as
  "tar, optionally gzipped" and mgmt gunzips, but hostd's `Unpack` doesn't,
  so a gzipped deploy is accepted and fails on every host. Support gzip
  everywhere (recommended) or nowhere.

Known and already filed: #922 (FZ-02), hostd's `StripJSONC` accepts
documents hujson refuses; it shows up here as mgmt refusing a bundle hostd
accepts (`FuzzBundleReaders`) and as `InBundle` reading flags out of a
config hujson can't read (`FuzzInBundle`). Both only log it, naming #922:
the gate for that finding is `hostd/bundle` `FuzzStripJSONC` (already in
`scripts/fuzz.sh`'s skip list), so these two targets stay fuzzable in the
nightly strict run. `FuzzBundleTar` is gated on #1005/#1006 and is in the
skip list with them.

Two harness false positives found and fixed during the campaigns, neither
a bug in the code under test: `queuecfg`'s round trip told `[]` from `nil`
(`"consumers": []` decodes to an empty slice that `omitempty` drops), and
`FuzzSplit`'s reconstruction aligned a statement's text greedily, which
misfires when the text also starts a dropped comment (`"/**/;/"`) or a
byte of it starts a multi-byte space `TrimSpace` removed (`"\u00a0\xc2"`);
the alignment now backtracks over rune-boundary candidates.

Observations, not filed: three rules for a workload name coexist
(`api/openapi.yaml` `^[a-z0-9][a-z0-9-]{0,62}$`, `svcbind` the same but
without a trailing dash, `hostd/bundle.ValidWorkload` `{0,40}`), so a
service binding can name a workload no deploy can create; and
`BundleStateful` counts a node app's `durable_objects` (hostd ignores them
for `runtime: node`), which is the conservative direction and is logged,
not gated. `bundlePlacement` (unexported) is not covered.

## Tests

Merged `origin/master` (62 commits, among them #1002 fuzz-infra and #1004
fuzz-wire-formats) before opening the PR, no conflicts; every result below
is from the merged tree. `scripts/fuzz.sh` (`FUZZ_LIST=1`) discovers the
ten targets; `FuzzBundleTar` has a skip-list entry naming #1005 (and #1006).

Seed runs (what `make test` runs; `go test -count=1 -run '^Fuzz'` on the
seven packages, `./mgmt/` with `-run '^Fuzz'` only): all `ok`. The same with
`TW_FUZZ_STRICT=1`: all `ok` except `mgmt` `FuzzBundleTar`, which fails on
the committed #1005/#1006 seeds by design (skip-listed in `scripts/fuzz.sh`).
Unit tests of the packages changed: `go test ./internal/auditfmt/
./internal/svcbind/ ./internal/d1mig/ ./hostd/bundle/` ok. `make lint` ok
(a first run failed staticcheck ST1018 on two seeds written with raw U+202E,
U+00A0 and U+2028 characters; they are `\u` escapes now). The full suite ran
in CI only.

Campaigns, `go test -run '^$' -fuzz '^<Name>$' -fuzztime 45s -parallel 2 ./<pkg>/`
(the two re-runs after harness fixes with `-parallel 1`; `FuzzSplit`'s final
run 60 s):

| Target | Time | Execs | New interesting | Result |
| --- | --- | --- | --- | --- |
| `mgmt` `FuzzBundleReaders` | 45 s | 237,180 | 89 | clean (#922 logged) |
| `mgmt` `FuzzBundleTar` | 46 s | 39,115 | 1 | clean (#1005, #1006 logged) |
| `queuecfg` `FuzzFromWrangler` | 45 s | 1,467,201 | 325 | clean after the `[]`/`nil` harness fix (first run: false positive at 1.5 s) |
| `queuecfg` `FuzzValidName` | 46 s | 4,175,679 | 12 | clean |
| `svcbind` `FuzzFromWrangler` | 45 s | 3,220,477 | 537 | clean (binding cap found by the seed run, fixed) |
| `svcbind` `FuzzValidNames` | 45 s | 3,587,728 | 32 | clean |
| `compatflags` `FuzzInBundle` | 46 s | 75,570 | 98 | clean (#922 logged) |
| `auditfmt` `FuzzDescribe` | 46 s | 1,530,382 | 284 | clean (`%!s` found by the seed run, fixed) |
| `d1mig` `FuzzSplit` | 60 s | 9,566,130 | 71 | clean after the `onlyComments` fix and two alignment fixes (runs 1–3 stopped at 3 s, 6 s, 0.3 s) |
| `hostd/vm` `FuzzKernelArch` | 45 s | 89,523 | 2 | clean |

