# install-skill-1128: install by asking your agent (#1128)

## What

- New embedded skill `agent/skills/tw-install/SKILL.md` (steps 1–9 from the
  issue: platform check, reuse an existing install, npm or `get.sh` only,
  PATH with consent, `tw doctor --json`, `tw init` + `tw dev --once` smoke
  test, `tw agent setup --dry-run` then `--yes` only with consent, hand
  `tw up` / `tw link` to the user, troubleshooting and bug reports).
  `tw agent setup` installs it like the others; `tw agent show tw-install`
  prints it.
- `release.yml` uploads it as the release asset `INSTALL-SKILL.md` and
  checks the asset is on the draft; `scripts/release-check.sh` fails if
  the skill or that upload line is missing; `TestSkillsParse` fails if the
  skill is gone. `TestSkillCommandsExist` / `TestSkillsWellFormed` check
  every `tw` command, flag and `tw docs show` ref in it.
- README Quick start › 1. Install opens with the paste-to-agent line;
  `docs/INSTALL.md`, `docs/agents.md` (new section and skills-table row),
  `docs/RELEASING.md` (asset list) and `llms.txt` point at it.
- `agent/skills/tw/SKILL.md`: an agent may install tw when the user asked,
  through `tw-install` only (decision 2).

## Manual run (this Mac, macOS arm64, 2026-12-22)

Followed the skill by hand against the published v0.9.0, with a scratch
`HOME` (no touch of the real `~/.tailworks`), `env -i`:

- step 1: Darwin arm64, `sysctl -n hw.optional.arm64` = 1, Node present;
- step 2: no `tw` on PATH, no `~/.tailworks/bin/tw`;
- step 3 (tarball): `curl … get.sh | sh` verified the signature and
  SHA256SUMS and installed 0.9.0; step 3 (npm, separate scratch HOME, npm
  prefix in it): `npm install -g tailworks` installed 0.9.0;
- step 5: `tw doctor --json` `ok: true` for both (tarball: no warn/fail;
  npm: `microvm_tier` warn, expected without the guest package); the
  tailnet rows `skip` before `tw up`, the `containers` row is a `skip`
  with an optional erofs-utils fix (the skill now says not to apply it
  unasked);
- step 6: `tw init hello` + `tw dev --once --port 0 --json` → `smoke.status`
  200;
- step 7: `tw agent setup --dry-run` failed `not_installed` in a HOME with
  no agent config dir (the skill now says to pass `--agent <yours>`);
  with `--agent claude` it printed the plan; without a terminal and
  without `--yes` it refused with `confirmation_required`, as the skill
  expects;
- `tw version --check`: "tw 0.9.0 is the latest release".
- Stopped at the step 8 handoff (`tw up` is the user's).

Remaining (needs a release that ships the asset): the issue's clean-machine
run with Claude Code and one other agent on macOS arm64 and Linux amd64,
from the paste line alone.

## Tests

- `go test ./agent/ ./cmd/tw -run 'TestSkill|TestCommandsParse|TestAgentSetupSnapshot|TestCLIReference'`: pass
  (golden `cmd/tw/testdata/agent-setup.golden` updated with `-update`)
- `go test ./docs/`: pass (TestLLMsTxt)
- `sh scripts/release-check.sh v0.9.0`: ready (before the changes fragment
  was added; with it pending, the fragment check fails as designed)
- `make lint`: pass
- `make test` (mbp runner, after merging origin/master): pass
