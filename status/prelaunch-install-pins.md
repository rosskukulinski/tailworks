Last update: 2026-12-12 PT. INSTALL.md happy path first and fixed facts (#863); workerd and package pins in the docs fixed and tested (#869).

# prelaunch-install-pins

## What changed

- `docs/INSTALL.md` (#863): the "no root" sentence names the two Linux
  exceptions (`sudo tw host setup --microvm`, `sudo loginctl enable-linger`).
  The link list at the top is cut to the quick start, troubleshooting and
  upgrading. Windows is mentioned once, in Prerequisites ("WSL2 is untested").
  "Try it without a tailnet" moved up, right after Prerequisites. Install with
  npm keeps the commands and the state sentence on top; the rest is under
  "Details". macOS "What you need" no longer asks for a 0600 file or a policy
  snippet. Step 3 is the short happy path, and the policy, secret-file and
  minting details are under "What `tw up` checks". `tw up` without a client
  asks on a terminal (checked in `cmd/tw/up.go`: prompts unless `--json` or
  no terminal). The workerd version is no longer repeated there.
- Sizes, measured from the v0.8.0 artifacts: GitHub tarballs 216 MB
  (darwin-arm64), 226 MB (linux-arm64), 238 MB (linux-amd64). darwin-arm64
  is 748 MB installed, and 274 MB of that is the guest (`share/tailworks/vm`).
  npm `dist.unpackedSize`: cli-darwin-arm64 470 MB, cli-linux-arm64 477 MB,
  cli-linux-amd64 488 MB, vm-darwin-arm64 274 MB, vm-linux-arm64 278 MB,
  vm-linux-amd64 307 MB. npm tarball downloads: cli-darwin-arm64 132 MB,
  cli-linux-amd64 146 MB, vm-darwin-arm64 87 MB, vm-linux-amd64 93 MB.
  `docs/RELEASING.md` was updated to match.
- `docs/install-testing.md`: "WSL2: not tested", under the Linux matrix.
- `docs/COMPAT.md`: the pinned-versions table now matches `package.json`.
  The `## Vercel AI SDK (`ai` 7.0.177) and `mcp-handler` 2.4.0` heading is
  still stale. It was left alone because a parallel branch (#955) is
  editing COMPAT.md, and the feature table's link to that heading's anchor
  would need to change in the same edit.
- `docs/security-model.md`: the shipped workerd is 1.20261208.1, V8
  15.9.128.39, re-checked 2026-12-12:
  - All three npm binaries (darwin-arm64, linux-64, linux-arm64) carry V8
    15.9.128.39. This was read with `strings` for a single `NN.N.N.N` string,
    the same thing `internal/v8check` does.
  - V8 15.9.128.39's `bazel/defs.bzl` still sets `("sandbox", "false")`, and
    `BUILD.bazel` still lists `v8_enable_sandbox` as unsupported. workerd
    v1.20261208.1's `jsg.c++` still has the comment.
  - At run time (one Worker), there is a single 4 GiB region and no 1 TiB
    reservation. macOS arm64 was checked with `vmmap`; the 385 GB Guard
    region is present in every process. Linux arm64 was checked with
    `/proc/<pid>/maps` in the Lima `twd-dev` VM. Linux amd64 was not
    re-run, because the amd64 VM was unreachable.
- `docs/RELEASING.md`: the V8 example now points at the v0.6.0 workerd
  fragment instead of repeating a version.
- New `docs/pins_test.go` (runs in `make test-docs`):
  - `TestDocsWorkerdPin`: every `1.20YYYYMM.N` in `docs/*.md` and
    `README.md` must equal `internal/version.WorkerdPin`. "X and later" /
    "or later" is a minimum and only has to be no newer than the pin.
  - `TestCompatPinnedVersions`: every row of COMPAT's pinned-versions table
    must equal `package.json` exactly.
  - Both fail on master's docs (16 errors) and pass after the fix.
- Not changed: the ADRs (`docs/design/adr/055`, `056`) still name
  1.20261121.1, because they record what was measured then. The test
  covers only `docs/*.md` and the README.

## Tests

- `go test ./docs/ -run 'TestDocsWorkerdPin|TestCompatPinnedVersions'`:
  FAIL on master's four docs, PASS after the fix.
- `make lint`: ok.
- `make test-docs`: ok.
- `make test` (local, after merging origin/master): ok.
