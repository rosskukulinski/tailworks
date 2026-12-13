# ADR-021: All-in-one homelab mode: `tw up`

**Date:** 2026-11-07
**Status:** Superseded in part by ADR-042 (2026-11-15; see the amendment
below): the setec, issuer and "stores no auth key" parts. Originally:
Accepted (lead).
**Context:** The self-hosted prerequisites (setec, Postgres/S3, a KVM host, an issuer on a custom domain) are too heavy for a first run or a homelab. Ross plays all three roles there: operator, tenant admin, developer.
**Decision:**
- `tw up` runs mgmt, setec (homelab mode), SQLite leases and a Funnel-served issuer on one machine.
- That machine is the only host: microVM tier on Linux/KVM, process tier on macOS.
- It bootstraps from the machine's existing tailscaled login.
- It has two interactive consents: the policy diff, and creating the trust credential in the admin console (it opens the page pre-filled, and the user pastes back a public client ID).
- It stores no auth key.
**Amendment (2026-12-12, ADR review, issue #919):** The stack this decision
names was overtaken within a week. `tw up` runs mgmt and the host agent in
one process (`"mode": "single"`; `--separate-host` keeps them as two
children) with SQLite leases and file custody
([ADR-064](064-custody-default.md)); there is no setec in homelab mode and no
Funnel-served issuer, because ADR-042 removed WIF and mints with a tenant
OAuth client (`tw up --oauth-client-file`). "It stores no auth key" is
therefore false: the OAuth client secret, an auth-key equivalent, is stored
in the state directory (0600), and `tw backup` copies it with mgmt's custody
key. The two consents are now the policy snippet and the OAuth client
created in the admin console. The process tier is the default on Linux as
well as macOS; the microVM tier is opt-in (ADR-007 as amended). The
SQLite→Postgres copy *is* built: `tw-mgmt migrate --from sqlite`
([postgres.md](../../postgres.md)). The 10-minute metric has not been
measured ([#320](https://github.com/rosskukulinski/tailworks/issues/320)). Because one process holds the custody key, the
OAuth client secret and the audit signing key and also supervises tenant
code, a multi-tenant install should run `--separate-host` or add hosts with
`tw host add`; whether that should be the default is open ([#896](https://github.com/rosskukulinski/tailworks/issues/896)).
**Trade-offs:**
- The Funnel issuer on a `ts.net` name relaxes SEC-19. That's acceptable when operator = tenant, and it was documented in the design-phase DX.md (not published). `--issuer <custom domain>` restores it.
- With local-only durability, backup is opt-in.
- Moving the store to Postgres is the path to multi-host (a SQLite→Postgres copy was not built then: multi-mgmt ran `tw-mgmt -db postgres://…` directly, see [docs/services.md](../../services.md); since then `tw-mgmt migrate --from sqlite` copies a store, [postgres.md](../../postgres.md)).
**Success metric:** on a fresh Linux box already on a tailnet, the time from `curl … | sh` to the first private fetch from a deployed Worker is **≤10 minutes**, including both consents.
