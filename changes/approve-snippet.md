---
kind: fix
upgrade: []
---
An app page's `GET /_tw/approvals` from someone with no
`github.com/rosskukulinski/tailworks/cap/approve` grant now returns the
grant to add (`snippet`), not only `cap_missing`. Every approvals
`snippet` is now a complete grant: the caller's identity as `src`, and the
node's real tags and ports (or `tag:tw-mgmt` for `tw approve` and the
admin UI) as `dst`, instead of a placeholder. The `refund-approval`
template's page shows it, with a link to docs/approvals.md.
