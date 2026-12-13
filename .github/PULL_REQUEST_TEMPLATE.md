<!-- The full checklist is "Definition of done" in AGENTS.md; CONTRIBUTING.md is the short version. -->

## What changed and why



Fixes #

## Tests

<!-- The commands you ran and their results. What you skipped, and why. -->



## Checklist

- [ ] Merged `origin/master`, then ran `make lint test` (docs-only: `make lint-docs test-docs`)
- [ ] Ran the extra suites from AGENTS.md's table for what this touches
- [ ] Added `changes/<branch>.md` if `make changes-check` asks for one
- [ ] Ran `make api` / `make cli-docs` if the spec, a command, a flag or help text changed
- [ ] Updated `status/<branch>.md`
