# test-upgrade-plan-home

`cmd/tw` `TestUpgradePlanGolden` failed on any machine whose real home holds tw agent skills carrying tailworks' marker (the mbp test runner has `~/.claude/skills/tw`). `tw upgrade --plan` then adds the "refresh the agent skills" step (`agentRefreshStep`, which reads `os.UserHomeDir`), and that step isn't in the golden file. Three PRs on 2026-12-10 (#792, #793, #794) saw it on mbp only.

Fix: the test sets `HOME` to an empty dir under its temp dir.

Tests:
- With mbp's `tw` skill copied into a fake `$HOME`, the test failed before the fix and passes after it.
- It passes with the real home.
- `make lint`.
