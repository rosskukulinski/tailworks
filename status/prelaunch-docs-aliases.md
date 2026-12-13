# prelaunch-docs-aliases

Issue #871: `tw docs show` aliases.

- `README` → the repository README, `quick-start` / `quickstart` → its quick
  start, `docs-map` / `map` → the docs map; case-insensitive. An anchor on an
  alias replaces its own (`readme#install`). Code in `docs/aliases.go`.
- `README.md` still names the docs map, as `tw docs ls` lists it; `tw docs
  show README.md` prints a one-line hint under its title pointing at
  `tw docs show README`.
- `docs/README.md` mentions `tw docs show quick-start`; `tw docs --help`
  example updated, `docs/cli.md` regenerated.

Tests: `go test ./docs/...` ok (aliases in `TestShowAndSearch`);
`make cli-docs`; `make changes-check` ok (nothing upgrade-relevant);
`make lint` ok; `make test`: see the PR.
