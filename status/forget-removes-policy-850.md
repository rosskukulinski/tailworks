Last update: 2026-12-12 PT (merged origin/master after #948/#916: --keep-policy now requires --forget; go build, make lint, go test ./mgmt/... ./internal/policy/... ./cmd/tw/... ok). #850 option 2: tw undeploy --forget removes the tailnet policy entries tailworks wrote for the workload that nothing else needs.

## What's built

- `internal/policy/remove.go`: `RemoveWith` / `Remove` / `RemoveRetry` and
  `VerifyRemovalOnly`, the one non-additive policy write (RT-06 exception,
  LEDGER C12). Removed entries must pass `Check`; never `InfraTags`
  (tag:tw, tag:tw-mgmt, tag:tw-host) or grants/nodeAttrs naming them; grants
  and nodeAttrs only as exact matches; tagOwners and
  autoApprovers.services keys only whole and only when every value is one
  named; a tag the rest of the policy still references (grants, ACL
  `tag:x:80`, other owners, approvers, tests) stays. The result is
  re-verified to be the policy minus exactly those entries, then
  validated and written with If-Match (one retry). `ParseSnippet` reads a
  `Snippet.HuJSON` back.
- `mgmt/forgetpolicy.go`: attribution = `policy_apply` audit records of the
  tenant (mgmt chain, ok, changed, after the tenant's creation): their
  `added` is exactly what tailworks wrote. Candidates are entries written
  for the workload or needed by its latest deployment; minus what any
  other latest deployment (stopped ones too, every tenant on the same
  tailnet) needs, recomputed from bundle + namespaces as PreflightBundle
  does (tags, connects targets, src→dst pairs incl. the caller grant,
  public → tag:tw-public/funnel, Service); minus owner and reserved tags.
  Runs after the forget transaction; never fails the forget. Admin callers
  only (policy apply is admin-only); others get the entries in
  `policyNotRemoved`. Audited `policy_remove`.
- API: `keepPolicy` query param, `policyRemoved` / `policyNotRemoved`
  response fields, AuditKind `policy_remove`. CLI: `tw undeploy --forget
  --keep-policy`, help text, prints what was removed or why not.
- Docs: security/LEDGER.md C12, security/RED-TEAM.md RT-06 fix row,
  docs/cli.md, API contract, changes/forget-removes-policy-850.md.

## Tests

- `go test ./internal/policy/` ok (TestRemoveWith, TestRemoveWithKeepsOperatorKeys,
  TestRemoveWithChainedTags, TestRemoveRefused, TestVerifyRemovalOnlyRefuses,
  TestRemoveRetry, TestParseSnippet, TestMergeThenRemove).
- `go test ./mgmt/ -run Forget` ok (TestForgetRemovesPolicy,
  TestForgetPolicyKeptOrReported, TestForgetPolicyWriteDenied,
  TestForgetPolicyOperatorEntriesStay, TestForgetPolicyRemoval).
- `make lint` ok, `make test` ok (local, macOS), `make changes-check` ok, `make cli-docs`.
- Extra suites: none in AGENTS.md's table apply (no store/migration change).

## Known gaps

- Residual race: a deploy of another workload that starts needing an entry
  between the needs read and the write, without itself writing the policy.
  Its next preflight reports it missing; --apply-policy adds it back.
- With audit retention on, entries whose policy_apply record was pruned
  are no longer attributable and stay (safe direction).
- An owner tailworks appended to an operator-defined tagOwners key stays
  (keys are only removed whole).
- Not exercised against a real Tailscale/Headscale control plane.
