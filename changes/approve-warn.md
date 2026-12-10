---
kind: feature
upgrade: [protocol, cli-json]
---
`tw deploy` warns when an app has Workflows but no
`github.com/rosskukulinski/tailworks/cap/approve` grant lets anyone
approve them yet, and prints a grant to paste (with `src` for you to fill
in). The deploy still succeeds. `tw policy` adds an optional approvers
section with both grants (the app's page and `tw approve`); `--apply`
never writes it. The deploy preflight reports `unapprovedWorkflows`, and
`tw policy --json` has `approverGrants`.
