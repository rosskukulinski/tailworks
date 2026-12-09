# release-gate-skips

The v0.6.0 rehearsal (run 48368498351) failed two jobs on "the suite skipped
instead of running" (scripts/ci-suite.sh):

- `microvm-amd64` `e2e-vm`: `TestContainerScratchFresh` (security ledger
  C-scratch/C-coldboot, #340) needs `TW_CTR_IMAGES`, and no target ever ran
  it with images: `e2e-container` ran `-test.run TestContainerSmoke` only.
  `e2e-container` now runs `TestContainerSmoke|TestContainerScratchFresh`,
  and the `e2e-vm` steps (microvm-amd64, mac-firecracker) allow it to skip,
  as they already do for TestContainerSmoke.
- `test-images`: `TestDefaultAliasSourcesResolve` skips while every
  sandbox source digest is a placeholder. That step now allows the skip.

Verified by a rehearsal from this branch with
`only=test-images,microvm-amd64,mac-firecracker` (see the PR).

Also: `tailnet` failed in `e2e-public` on `doctor_public_probe` ("no public
DNS record ... yet"), although the public fetches had passed. Those dial
Funnel's address directly, while doctor resolves the name through public DNS,
which can lag by up to 10 minutes. The test now polls `tw doctor` for up to
10 minutes instead of checking once. A branch rehearsal can't run it (the
release environment only deploys from master and tags), so the tag run
checks it.

Also: `mac-vz` `e2e-vz` fails on `TestE2EVMPythonSnapshot`'s skip. That test
is Firecracker-only, like `TestE2EVMSnapshot`, which this step already allows
to skip.

Not fixed here (rehearsal only): the tarball npm check failed because
`tw upgrade 0.5.0-rc.<sha> --plan` planned `0.5.0`. `upgradeWantVersion`
drops the prerelease suffix. On a tag, VERSION has no suffix, so the
check passes.
