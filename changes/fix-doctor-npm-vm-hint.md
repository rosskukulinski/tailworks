---
kind: fix
upgrade: []
---
`tw doctor`'s fix for a missing or mismatched npm microVM guest package now
prints one shell line (`npm install -g @tailworks/vm-<platform>@<version> &&
tw down && tw up`). It used to print `… then tw down && tw up`; pasting
that made npm also install the unrelated `tw` package from the registry,
which failed with `EEXIST` on the `tw` binary.
