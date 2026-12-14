Last update: 2026-12-13 PT. v0.9.0 scratched before publishing; the release commit is reverted so 0.9.0 can be cut again.

# Revert the scratched v0.9.0 release commit

v0.9.0 was cut on 2026-12-13 (#1076, merge fa7477a6) and left as a draft
because one release job failed. The maintainer then scratched it: the
draft release and the `v0.9.0` tag were deleted the same day. Nothing was
published: no GitHub release, and no npm packages (npm publishing runs
only for a published release).

The release commit stayed on master, though: `VERSION` 0.9.0, the npm
packages at 0.9.0, a dated `CHANGELOG.md` section,
`internal/catalog/releases/v0.9.0.json`, and the fragments moved to
`changes/released/v0.9.0/`. `scripts/release-notes.sh` refuses to finalize
a version whose notes already exist, so 0.9.0 couldn't be cut again.

This branch reverts #1076 (`git revert -m 1 fa7477a6`). No later commit
touched its files. Master is back to `VERSION` 0.8.0 (the newest published
release) with every pending fragment in `changes/`, so the next cut,
0.9.0 again, collects them all, including everything landed since.

Kept from the release:

- the release run's fix to `changes/arch-store-checks.md`: the
  `store_corrupt` link is `docs/errors.md`, which resolves from
  `CHANGELOG.md` at the repo root (the site's dead-link check);
- `status/release-v0.9.0.md`, the record of that run.

## Tests

See the PR.
