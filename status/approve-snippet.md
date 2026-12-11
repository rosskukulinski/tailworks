Last update: 2026-12-09 PT. #713: approvals cap_missing says which grant to add.

## What changed

- `internal/approvecap/snippet.go`: `NodeGrant` (dst: the node's tags, ip
  tcp:80 plus tcp:443 with tailnet.https), `MgmtGrant` (dst tag:tw-mgmt,
  ip tcp:443, tcp:80) and `Snippet` (rendered with `policy.Snippet.Inline`).
  The old `Snippet` with its `"<the workload's tag>"` placeholder is gone.
- `hostd/approvals.go`: `GET /_tw/approvals` with no grant now returns a
  `snippet` (caller's tag or login as src, no workload/workflow narrowing).
  A refused decision's snippet names the node's real tags on the node, or
  tag:tw-mgmt for a decision through mgmt. `serveApprovals` takes the node
  (`o`) so it knows the tags.
- `refund-approval` template page: shows `snippet` in a `<pre>` with a link
  to docs/approvals.md, for the list and for a refused approve/reject.
- docs/approvals.md: what the snippet holds.

## Tests

- `go test ./hostd/ -run Approv`: pass (new `TestApprovalsListSnippet`,
  `TestApprovalDecisionSnippet`: snippet parsed into a policy passes
  `approvecap.Check`).
- `make templates-typecheck`: pass.
