# ADR-020: Operator journey: mgmt init, single-use host join tokens, tenant pools

**Date:** 2026-11-07
**Status:** Amended 2026-12-12 (see below). Originally: Accepted (lead). This
fills a gap Ross spotted: the operator side was missing from DX.md.
**Context (added 2026-12-12):** The design-phase DX document covered
developers and tenants but not the operator who installs and runs mgmt and
the hosts.
**Decision:**
- `tw-mgmt init` joins the operator tailnet as `tag:tw-mgmt`, through a login URL or WIF in CI. Its state lives in Postgres or S3, with custody in setec. It runs as N≥2 stateless replicas behind `svc:tw-mgmt`.
- Hosts join with `tw host add` → a **single-use join token with a 5-minute expiry**, minted by mgmt → `tw-hostd join --token`, after which the host persists its own node key. This implements DX-H1: no long-lived host secret.
- Tenants are assigned pools with `tw tenant set` (`max-objects`, `registrations-per-minute`).
- Day-2 verbs: `host drain`, `upgrade --plan`, `restore`, `status`, `freeze`.
- Paging conditions were defined in the design-phase DX.md journey 6b (not published; RFC §9 lists them).
**Amendment (2026-12-12, ADR review, issue #919):** Built with these
differences. There is no `tw-mgmt init`: `tw up` joins the machine's own
tailnet with its existing login and runs mgmt and a host in one process
(ADR-021, ADR-026); a replica set runs `tw-mgmt -db postgres://…` on
Postgres behind `svc:tw-mgmt` ([services.md](../../services.md)). S3 as a
store was never built, WIF is gone (ADR-042), and custody is a file store by
default, setec optional ([ADR-064](064-custody-default.md)). Host join is as
decided: `tw host add` writes a single-use join file and the host keeps only
its own node key. Pools are `tw tenant set` (`-max-objects`, store and
container quotas); the registration rate is mgmt's adaptive throttle, not a
per-tenant setting. Of the day-2 verbs, `tw host drain`, `tw upgrade`,
`tw restore` and `tw status` exist; `freeze` is not built.
**Consequences (added 2026-12-12):** The operator holds one secret per tenant
(the OAuth client) plus mgmt's custody key and state; all of it lives in the
state directory, which `tw backup` copies.
