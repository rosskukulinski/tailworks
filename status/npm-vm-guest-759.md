Last update: 2026-12-10 12:10 PT. npm installs get the microVM guest as an opt-in package (issue #759).

# npm-vm-guest-759: the microVM guest for npm installs

## What's built

- **Decision** (ADR-041 §9 note, 2026-12-10): option 1 of #759. A separate
  opt-in package per target, `@tailworks/vm-<os>-<arch>`, made by
  `scripts/npm-cli-packages.sh` from the same signed tarball (its `vm/` is the
  tarball's `share/tailworks/vm`; Linux includes firecracker + jailer), same
  version and os/cpu/libc. npm documents no tarball size limit; the guest
  package is ~88 MB packed / ~265 MB unpacked, smaller than the
  `@tailworks/cli-*` packages (~127-138 MB packed) that already publish.
- `internal/npminstall/vm.go`: `FindVM` (Node-style lookup from the platform
  package: global and project installs), `VMDir` (refuses another version,
  with the `npm install -g @tailworks/vm-<t>@<v>` fix), `SelfVMDir`.
- `internal/hostdrun`: `VMAsset` looks in the guest package after the
  release's `share/tailworks/vm`; tw-hostd logs why a guest package isn't
  used (`npmguest.go`).
- `cmd/tw/npm_vm.go`: `vmShareDir` (doctor's firecracker + microvm_tier rows,
  `tw host setup --microvm`), `npmGuestProblem` (doctor `install`,
  `containers` (macOS and Linux), `microvm_tier`, `firecracker`; setup's
  `not_installed`), npm upgrade/uninstall commands include the guest package,
  and the sudo setup hint names the platform package's own `bin/tw` (sudo's
  PATH lacks npm's bin and often node).
- `scripts/npm-publish.sh`: publishes the guest packages last (a failure
  never holds back the CLI). `scripts/npm_cli_test.sh` and
  `scripts/ci-npm-cli-check.sh` cover the guest package (on macOS also the
  tw-vz entitlement after npm pack + install).
- Docs: INSTALL.md (npm section, Linux microVM section), containers.md
  (Platforms), RELEASING.md, upgrading.md.

## Tests run

- `go test ./internal/npminstall ./cmd/tw -run 'NPM|FindVM|…'`: ok.
- `sh scripts/npm_cli_test.sh` (`make npm-cli-test`): ok.
- macOS arm64, end to end: `make release RELEASE_VERSION=0.6.1-npmvm
  RELEASE_TARGETS=darwin-arm64` with the v0.6.0 release's vz guest, then
  `bash scripts/ci-npm-cli-check.sh dist darwin-arm64 0.6.1-npmvm`: ok
  (including step 6: guest found, tw-vz entitlement intact). Then a
  throwaway Headscale in Docker + `TW_STATE_DIR` under /tmp, tw from an
  `npm install -g` prefix: without the guest doctor's `containers` row names
  the package; with a 0.6.0 guest it's refused (doctor + hostd log); with the
  matching guest `tw up` shows `microvm … containers`, `tw doctor`
  `containers: ok`, and `tw deploy` of an nginx `image: ./Dockerfile` app
  behind a DO was placed and served "hello from nginx…" to a tailnet client.
- Linux arm64 (Lima `twdl-kvm-u24`, KVM, Ubuntu 24.04): npm install of
  0.6.1-npmvm packages (v0.6.0's linux guest), doctor without the guest names
  the package (`microvm_tier`, `firecracker`, `containers`); with it,
  `sudo <cli pkg>/bin/tw host setup --microvm` installed firecracker + jailer
  from the guest package and `microvm_tier` is ok. Undone afterwards.

## Not verified

- Linux amd64 (same code; release.yml's ci-npm-cli-check checks the package
  and the firecracker row per platform at release time).
- A microVM deploy on Linux from the npm install (doctor ok only).
- A real publish: the three `@tailworks/vm-*` names need a first manual
  publish and trusted publishers (see the PR body).
