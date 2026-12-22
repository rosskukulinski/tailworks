# workerd-patched-fresh-clone

Fixes `scripts/workerd-patched.sh` failing on its first run on a machine
without a workerd checkout (found for #1158, reported on PR #1157).

## Cause

The script clones workerd with `git clone --filter=blob:none --no-checkout`.
That leaves an empty index, and `git status --porcelain --untracked-files=no`
reports it as every file staged for deletion. The local-changes guard then
died before the tag was checked out:

    workerd-patched: .../workerd-src has local changes; commit or discard them (it is a build checkout)

## Fix

The guard runs only on an existing checkout, and the tag checkout is
`checkout -f`. That drops the empty-index state on a fresh clone. For an
existing checkout, the guard has already shown there's nothing to lose.
Skipping the guard alone wasn't enough: a plain `checkout -B` from the empty
index carries the staged deletions onto the tag.

## Tests

Ran the real script with `TW_WORKERD_SRC` and `TW_WORKERD_CLUSTER_DIR` in a
scratch dir, and a stub `bazelisk` that exits 1 after printing its args:

- Fresh clone: the clone, tag fetch and both patches applied
  (`v1.20261217.1 + 2 patches at fc4e0bafd`). The tree is clean and the
  script reaches `bazel build`. Before the fix it died at the guard.
- Rerun on the existing checkout: same result.
- Existing checkout with a modified file: still refused with "has local
  changes".
- `make changes-check`: ok, no upgrade-relevant paths changed.
- `make lint test`: passed (exit 0, 81 Go packages ok, no failures).

Not run: a full bazel build. The change only touches the git steps before
bazel.
