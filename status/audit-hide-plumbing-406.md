# audit-hide-plumbing-406 (#406 item 4)

The maintainer chose "hide by default" for the plumbing audit kinds.

## Done

- `internal/auditfmt/plumbing.go`: the hidden set, one kind per line (the
  14 from status/audit-who-did-what.md's review), shared by `tw audit`
  and the console.
- `tw audit` text view hides them and prints
  `N plumbing records hidden (kind ×n, …); --all or --kind <kind> shows them`.
  `-n` counts shown records. New `--kind` (comma-separated or repeatable,
  sent as the API's `kind` filter). `--all` with an object, `--human` or
  `--trace` shows plumbing; `--trace` now wins over `--all` (it was ignored).
  `--json` is complete (unchanged).
- Console `/ui/audit`: hides them without an event filter, per page, with
  a "Show them" link (`all=1`, kept by the pager). Overview and object
  page recent records are unchanged (every kind).
- Docs: docs/cli.md (`make cli-docs`), security-model.md (new section
  "What `tw audit` shows" with the list), cli-json.md, ADMIN-UI.md,
  limits.md; changes fragment.
- Nothing removed from the audit log, the API or the MCP `audit` tool.

## Tests

See the PR body.

- `make lint`: pass (local, after merging origin/master).
- `make test` (offloaded to mbp with mbp-test.sh): pass.
- `go test ./internal/auditfmt/ ./mgmt/ui/ ./cmd/tw/ -run 'Plumbing|TestAudit'`: pass.
- `make changes-check`: ok; fragment changes/audit-hide-plumbing-406.md anyway (CLI output default).
- `make demo-test`: not run. The demo prints `tw audit <agent>` in step 10 but
  asserts nothing about it; its expected kinds (create, mint, ready, kill)
  are not hidden.
