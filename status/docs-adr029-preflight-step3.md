Last update: 2026-12-13 PT. ADR-029's implementation notes now record that D6 step 3 isn't built.

# ADR-029 D6 step 3 (docs)

Found while fixing #1104 (audit-2026-12, tracking #855). ADR-029 D6 lists
five deploy preflight steps. Step 3, the public node's netmap HTTPS and
Funnel flags (`https_required` / `funnel_required`), was never built:
`https_required` appears in no code, and the only `funnel_required` is the
policy check (step 2, `cmd/tw/public.go`). The other steps are built:
the tenant gate (`public_ingress_not_allowed`), the name check (moved to
after the join, already in the notes as `public_name_taken`) and the
certificate prefetch (`netd/public_serve.go`).

The implementation notes now say so, and what happens instead: the deploy
succeeds, hostd retries the Funnel listener while the workload is exposed,
and `tw doctor` / `tw deploy --wait-public` point at `https_certs`,
`funnel_attr` and `public_probe`.

Whether to build the refusal is a product decision, so this branch doesn't
build it.

## Tests

- `sh scripts/docs-only.sh`: exit 0 (docs-only branch).
- `make lint-docs test-docs`: exit 0.
- `scripts/check-secrets.sh`: ok.
