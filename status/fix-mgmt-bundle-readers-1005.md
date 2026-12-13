Last update: 2026-12-12. mgmt reads a bundle's config files exactly as hostd does (#1005).

# fix-mgmt-bundle-readers-1005

Issue #1005 (audit-2026-12, fuzzing): mgmt's bundle readers picked the
shallowest file with a matching *base name* anywhere in the tar
(`app/tailworks.jsonc` counted) and skipped entries hostd's `bundle.Unpack`
refuses. So mgmt placed, fenced, claimed a public name for and read crons
from a config hostd never runs, and accepted tars every host then refused.

## What changed

- `hostd/bundle`: `Unpack` is now `UnpackSelect(r, nil)`. `UnpackSelect`
  makes the same checks on every entry (unsafe paths, non-regular entries,
  `MaxBundle`) but keeps only the paths `keep` accepts.
- `mgmt/bundle_files.go`: `bundleFiles` (moved out of `mgmt/bundle.go`)
  gunzips if needed (gzip is #1006, left as it is) and calls
  `bundle.UnpackSelect` keeping only the requested root paths. No base-name
  match, no shallowest logic, no `node_modules/` special case, no per-file
  1 MiB truncation (hostd reads the whole file).
- `BundleConfig` reads `files["tailworks.jsonc"]` through `bundleFiles`.
  Every reader (`BundleConfig`, `BundleCrons`, `BundleQueues`,
  `BundleContainers`, `BundleStateful`, and the other `bundleFiles` callers)
  now errors on a tar hostd refuses. The deploy and its dry run return
  `400 bad_bundle` (`BundleCrons` runs first in both deploy paths).
- `api/openapi.yaml`: the CreateDeployment description says the root
  `tailworks.jsonc`, not the shallowest one. `make api` regenerated
  `docs/contracts/mgmt-api.md`.
- Tests: `mgmt/bundle_files_test.go`. `TestBundleFilesReadRootOnly`
  covers a bundle whose only config is `app/tailworks.jsonc` +
  `app/wrangler.jsonc`: hostd has no config, and mgmt now has none either
  (no tier, no crons, not stateful). Root configs win over nested ones.
  `TestBundleFilesRefuseWhatUnpackRefuses` covers escaping, absolute,
  backslash, control-byte, symlink and hard-link entries: Unpack refuses
  each one, and so does every mgmt reader. `TestAPIDeployRefusesEscapingBundle`
  checks that `../tailworks.jsonc` gets `400 bad_bundle` (deploy and dryRun)
  and that nothing is assigned. In `TestBundleCrons`, the `shallowest` case
  is now `root only` and expects no crons.

## Not done here

- The issue's `FuzzBundleTar` gates. That harness (`mgmt/fuzz_bundle_test.go`,
  #943, branch `fuzz-config-readers`) is not on master or on any pushed
  branch, so there are no `strictf` gates to make fatal and
  `TW_FUZZ_STRICT=1 go test -run '^FuzzBundleTar$' ./mgmt/` has nothing to
  run. When #943 lands, its #1005 gates can be fatal: the unit tests above
  cover the same seeds.

## Tests

See the PR body for the commands run and their results.
