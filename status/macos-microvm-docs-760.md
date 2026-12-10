Last update: 2026-12-10 13:00 PT. macOS microVM tier: docs, a tw doctor row, containers.md start() (issue #760).

# macos-microvm-docs-760

Branched from `npm-vm-guest-759` (#759, PR #773): the macOS section's npm
requirement and the doctor row's npm case use its guest package.

## What's built

- `docs/INSTALL.md`: "macOS: the microVM tier (Virtualization.framework)":
  requirements, the guest and where hostd looks, restart after installing
  (`tw down && tw up`), how to check (tw up's line, `tw host ls --json`,
  `tw doctor`), Rosetta (`tw-hostd -vm-rosetta` on a `tw host add` host; `tw
  up` can't pass it), limits (no guest RAM scan on vz, development grade
  for untrusted tenants, no warm pool/snapshots). Linked from the
  prerequisites table, the doctor checks table and containers.md.
- `tw doctor` on macOS: `microvm_tier` row (`cmd/tw/doctor_microvm_mac.go`
  decides from probes; `_darwin.go` gathers them, runs `tw-vz -check` once).
  Reasons: npm install without/with another guest, no guest, no tw-vz, tw-vz
  can't configure a VM (entitlement), hostd started without the tier.
- `containers` row: names that reason (macOS) or doctorMicroVM's (Linux)
  instead of "the microVM tier is off".
- `tw up` on macOS without the tier: `tier: process [...; microVM tier off:
  see tw doctor]`.
- Finding: the `tw up --service` LaunchAgent's PATH is `<tw bin>:/usr/local/bin:/usr/bin:/bin`,
  so Apple-silicon Homebrew's `/opt/homebrew/bin/mkfs.erofs` wasn't found
  and containers were off under the service. hostd/image now falls back to
  `/opt/homebrew/bin/mkfs.erofs` (`hostd/image/mkfspath.go`).
- `docs/containers.md`: `start()` on a host without containers returns
  without throwing; `monitor()` and `exec()` reject with `tier_unavailable`;
  `getTcpPort().fetch()` fails with "not running". Pinned by
  `js/packages/tailnet/test/container.test.js`.

## Tests run

- `go test ./cmd/tw -run 'MacMicroVM|ContainersNames|NPM|Container'`,
  `go test ./hostd/image -run LookMkfs`, `node --test
  js/packages/tailnet/test/container.test.js`: ok.
- On this Mac, an npm install (PR #773's packages, this branch's tw):
  `microvm_tier` ok / npm guest missing / tw-vz missing / tw-vz re-signed
  without the entitlement each gave the expected row; with a running tw-hostd
  (throwaway Headscale + state dir) `microvm_tier` and `containers` ok, and
  without the guest both name the npm package.

## Not verified

- The LaunchAgent erofs fallback under a real `tw up --service` (it would
  replace this machine's own dev.tailworks.up service); covered by the unit
  test.
