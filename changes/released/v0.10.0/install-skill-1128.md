---
kind: feature
upgrade: []
---
Install by asking your coding agent: paste
`Read https://github.com/rosskukulinski/tailworks/releases/latest/download/INSTALL-SKILL.md and install tailworks on this machine.`
into Claude Code, Codex or another agent. The new `tw-install` skill, attached to every release as `INSTALL-SKILL.md`,
checks the platform, installs with npm or the signature-checked `get.sh`, runs `tw doctor` and a `tw dev --once`
smoke test, offers `tw agent setup`, and hands `tw up` to you: the agent never sees the OAuth client secret.
`tw agent setup` installs it like the other skills, and `tw agent show tw-install` prints it for re-checks and
upgrades. The core `tw` skill now lets an agent install tailworks when the user asked for it, through this skill only.
