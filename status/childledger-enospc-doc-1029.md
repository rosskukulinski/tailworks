Last update: 2026-12-22. hostd child ledger: the full-disk window is documented, not closed (#1029, option c).

## What changed

- `hostd/childreap.go`: the ledger comment says what a full disk costs.
  `saveLocked` can't write `children.json` under ENOSPC, so the file keeps
  the list from before the disk filled; a hostd crash before space returns
  leaves workerds spawned in that window unreaped by the next hostd. The
  in-memory ledger stays complete and the first save after space returns
  rewrites the full list.
- `docs/hosts.md`: new section "When a host's disk is full" with the same,
  for operators.

No behaviour change. The maintainer's call on the issue: a full disk isn't
expected to work normally.

## Tests

See the PR body.
