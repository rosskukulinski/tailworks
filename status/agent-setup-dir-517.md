Last update: 2026-11-29 PT. `tw agent setup [dir]` / `tw agent remove [dir]` (issue #517); `--scope` and `--dir` removed.

## What changed

- `cmd/tw/agent_dir.go` (new): no positional = user scope; one positional =
  project scope in that directory (abs + stat + is-dir). Refused with
  `bad_request`: more than one argument; a non-directory (fix: "to choose
  agents use --agent <id>"); the home directory itself, also through a
  symlink (fix: "for your home directory run `tw agent setup` with no
  argument"), so `tw agent setup .` from `~` can't write `~/AGENTS.md` /
  `~/GEMINI.md`.
- `--scope` and `--dir` are gone with no deprecation period (maintainer
  decision on #517); `changes/agent-setup-dir-517.md` marks it breaking.
- Same-change updates: usage line (main.go), Cursor's NoUser text
  (agent/agent.go), `tw upgrade`'s skills refresh now execs
  `tw agent setup --yes --refresh` (the refresh is unreleased, so no shipped
  tw passes `--scope user` to a new binary), uninstall and upgrade hints,
  docs/agents.md, docs/upgrading.md, golden, skills_test must-fail cases
  (`agent setup --agent` missing its value, and `--scope project` now
  unknown), `make cli-docs`.
- Grep of scripts/, e2e/, docs/, templates/, js/, Makefile, .github/: no
  other uses of `--scope` / `--dir` for tw agent.

## Tests

- `go test ./cmd/tw ./agent -run 'TestAgent|TestSkill|TestCLI|TestPlan'`: ok
  (new `TestAgentSetupDirArg`; `TestAgentSetupSnapshot` golden regenerated).
- `make lint`: ok.
- `make test` (via mbp-test.sh): ok.
- Extra suites: none in AGENTS.md's table apply (no templates, SDK,
  wrangler, demo or install changes).
