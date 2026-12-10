---
kind: feature
upgrade: [protocol, cli-json, config-default]
---
`tw approve` now lists too: with no instance (`tw approve`,
`tw approve <workload>`) it shows the Workflow approvals waiting for a
decision, and `--decided` adds the decided and timed-out ones. With
`<workload> <instance>` it decides, as before. `tw approvals` still works
as a hidden alias that only lists (and still takes `--all`); given a
second positional it is refused with `bad_request`, so it can never
decide. `--reject`, `--comment`, `--workflow` or `--step` without
`<workload> <instance>`, and `--decided` with one, are `bad_request`.
The list's `--json` schema is now `$defs/approve.list` (was
`$defs/approvals`); the document itself is unchanged. The `openapi.yaml`
change is description text only.
