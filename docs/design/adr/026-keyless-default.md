# ADR-026: Keyless by default: tailnet identity for every tailworks connection; WIF for minting; API keys only as an explicit fallback

**Date:** 2026-11-08
**Status:** Superseded in part by ADR-042 (2026-11-15): decision 3 (WIF minting, API keys as the fallback); tailworks mints with an OAuth client only. Decisions 1, 2 and 4 stand. Accepted 2026-11-08 (Ross). Implementation: tailworks M10.
**Context:** The first product flow shipped the test-harness shortcut: `tw up --api-key-file`, a CLI that only reached mgmt over a local unix socket, and interactive login refused. Ross: "We shouldn't have to use an API key. We've got Tailscale identity built into the connection." The RFC (§4.4) and ADR-013 had already specified WhoIs-authenticated mgmt and WIF minting.
**Decision:**
1. **Operator node:** `tw up` joins mgmt/hostd to the tailnet by tsnet interactive login (browser URL), advertising `tag:tw-mgmt`/`tag:tw-host`; state persists, so later runs need no login.
2. **Developer ↔ mgmt:** mgmt serves its API on its own tsnet node and authenticates callers by **WhoIs** (`autogroup:admin` or app cap `github.com/rosskukulinski/tailworks/cap/admin` from a grant to `tag:tw-mgmt`; hosts by `tag:tw-host`). `tw link <mgmt>` makes every CLI command remote over the developer's own Tailscale connection; `deploy` uploads the locally built bundle; audit carries the WhoIs login.
3. **Minting:** WIF is the default mint mode: mgmt's OIDC issuer over Funnel, one-time trust credential in the admin console, only public client IDs stored. `--api-key-file` remains as labelled fallback mode.
4. macOS gets a LaunchAgent for `--service`.
**Amendment (2026-12-12, ADR review, issue #919):** Decision 3 was built (an
issuer node over Funnel, HTTPS certificates for its name, a signing key in
custody, a console step per tenant, an e2e suite) and removed seven days
later by ADR-042, which mints with a per-tenant OAuth client only and has no
API-key fallback. ADR-042's Context says why: three onboarding paths and
three branches in `tw up`, `tw doctor` and the broker. The "honest limit"
below stands: minting a device needs a control-plane credential, and that
credential is now the OAuth client secret in the state directory (0600).
**Consequences (added 2026-12-12):** Decisions 1, 2 and 4 are the auth model
today: tailnet identity (WhoIs) for every tailworks connection and `tw link`
for the CLI. The keyless *minting* goal is not met and is not pursued; the
console step remains.
**Honest limit:** creating *new* devices needs a control-plane credential; connection identity cannot do it. WIF is the keyless option, and the one-time console step remains until Tailscale offers a "connect a platform" flow and tag-scoped scopes (DX-fit asks #1 and #3).
