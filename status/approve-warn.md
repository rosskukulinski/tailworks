Last update: 2026-12-09 PT. #712: tw deploy / tw policy warn when an app's Workflows have no approver grant.

Stacked on `approve-snippet` (#713): uses `approvecap.NodeGrant` /
`MgmtGrant` from there.

## What changed

- mgmt preflight: `unapprovedWorkflows` (`mgmt/approverspreflight.go`):
  the bundle's wrangler `workflows` that no cap/approve grant covers (dst
  the workload's tags, `tag:tw-mgmt` or `*`, and values allowing the
  workload and Workflow: `approvecap.Covers`). Never makes `ok` false.
  `api/openapi.yaml` PreflightResult gains the field (`make api`).
- `tw deploy` (`cmd/tw/approvers.go`): one warning line plus a grant to
  paste (`src` `"<who approves>"`), also in `--json` `warnings`. Silent when
  mgmt can't read the policy or the app has no Workflows.
- `tw policy`: optional approvers section (both grants of
  docs/approvals.md, real tags and Workflows); `--json` `approverGrants`.
  `--apply` never writes it.
- docs/approvals.md, refund-approval README "Run it".

## Tests

- `go test ./cmd/tw -run TestApprover`: pass (warns / covered / no
  Workflows / unreadable policy).
- `go test ./mgmt -run 'TestUnapprovedWorkflows|TestBundleWorkflows'`: pass
  (no grant, grant to the workload tag, grant to tag:tw-mgmt, other tag,
  other Workflow, other workload).
