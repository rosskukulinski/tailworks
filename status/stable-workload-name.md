# stable-workload-name (issue #714, part 1)

A workload's entry node is named `t.Name(workload)` (`tw-<workload>` behind
the host prefix); per-object nodes keep ID names. Design and edge cases:
`mgmt/workloadname.go`, `hostd/entryname.go`, ADR-006 amendment
2026-12-09.

- mgmt: `entryNodeName` picks the name (ID-derived for public workloads,
  reserved names, and hosts without the `workload-node-name` feature);
  CreateObject uses it, Deploy renames a live entry row
  (`syncEntryNodeName`, deleting a killed public node's device first), and
  assignments carry `workloadHostname` (openapi).
- hostd: advertises `workload-node-name`; renames an existing entry node
  in place (netd SetHostname) at deploy, and before creating a public node;
  reverts if control gives another name; reports the new MagicDNS to mgmt.
- `e2e/cliflow/multi.go`: two tenants on different tailnets now share the
  workload node name; on testcontrol (one MagicDNS domain) the cross-tenant
  "workload FQDN" probe is that tenant's own node, so it's skipped there.

Part 2 (template service binding) is branch `ai-agent-mcp-binding`, PR #727.

## Tests

- `make lint`: pass. `make test` (mbp): pass.
- New tests: `mgmt/workloadname_test.go`, `hostd/entryname_test.go`: pass.
- `make e2e-upgrade`, `make e2e-headscale`, `make e2e-placement`: pass.
- `make e2e-multimgmt`: pass (rerun alone after a run that collided with
  another agent's on the shared `tw-mm-pg` container).
- `make demo-test`: not validated; every attempt overlapped another
  agent's run that shares `/tmp/tw-demo-hs` and its containers.
