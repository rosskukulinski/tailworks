# prelaunch-issue-forms

Issue #858: issue forms, pull request template, chooser links.

- `.github/ISSUE_TEMPLATE/`: `bug.yml`, `compat.yml`, `feature.yml`, and
  `config.yml` (blank issues off; security → private advisory form per
  SECURITY.md; questions → GitHub Discussions).
- `.github/PULL_REQUEST_TEMPLATE.md`: skeleton of AGENTS.md's definition of
  done.
- The Discussions link only works once Discussions is enabled (#859).
- Labels used (`bug`, `documentation`, `enhancement`) already exist.

Tests: the forms parse as YAML; `make lint-docs test-docs` ok; `make lint`
ok; `make test`: see the PR. The rendered chooser and the community
profile can only be checked after merge to the default branch.
