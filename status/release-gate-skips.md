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
