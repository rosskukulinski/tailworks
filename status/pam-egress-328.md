Last update: 2026-12-10 PT. #328 (raw TCP egress with Tailscale PAM): no test run was possible, so this is a docs-and-code answer to each question.

# Raw TCP egress (`connect()`) through Tailscale PAM (#328)

## What was possible

The `e2e-real` test tailnet doesn't have PAM. Read-only API calls found no
connector device, no `tag:border0-managed` and no `tailscale.com/cap/pam`
grant in its policy. Enabling the beta, installing a connector and
creating a PAM service all happen in the admin console, which is outside
what an agent may change. So nothing below comes from a run. Each answer
is sourced from one of these:

- **docs**: Tailscale's public PAM docs, read 2026-12-10 ([overview](https://tailscale.com/docs/privileged-access-management),
  [get started](https://tailscale.com/docs/privileged-access-management/get-started),
  [architecture](https://tailscale.com/docs/privileged-access-management/architecture-and-concepts),
  [PostgreSQL](https://tailscale.com/docs/privileged-access-management/how-to/access-database/postgresql),
  [TCP](https://tailscale.com/docs/privileged-access-management/how-to/access-tcp-service),
  [HTTP](https://tailscale.com/docs/privileged-access-management/how-to/access-http-service),
  [control access](https://tailscale.com/docs/privileged-access-management/how-to/control-access),
  [session duration](https://tailscale.com/docs/privileged-access-management/how-to/limit-session-duration),
  [session logs](https://tailscale.com/docs/privileged-access-management/session-logs)).
- **code**: tailworks or tailscale.com source at the commit this file was
  written on.
- **run**: needs a run on a tailnet with PAM. Not answered yet.

## Answers

### 1. Can a tagged node open a Postgres session? (run)

- **docs:** a grant's `src` "can be an identity, group, device, or tag",
  and PAM "automatically creates a client service account for each tag in
  your tailnet". So a tag is a PAM identity.
- **docs:** for HTTP, a tagged workload sends a token for its tag's client
  service account in a `Border0-Token` header. The PostgreSQL guide
  describes interactive users only. It doesn't say whether a tagged node
  connecting over the tailnet is identified by its node identity (as
  users' devices are) or needs a token too. Postgres has no header to
  carry a token in.
- **run:** connect from `tag:tw-wl-*` (the Worker), from a facet object's
  node and from a plain-DO object, with a PAM grant whose `src` is the
  workload tag.

### 2. What does the driver have to send? (run)

- **docs:** users "don't need to know or manage the upstream PostgreSQL
  credentials". The connector logs in upstream with the credentials
  stored on the PAM service. The guide's example is
  `psql -h <service-name> -p 5432 -d <database-name>`, with no user and no
  password. It doesn't say what the connector does with the startup
  message's `user` (psql sends the OS user name) or with a password if the
  server asks for one. It gives no `sslmode` for the client leg.
- **code:** postgres.js always sends a `user` in the startup message and
  answers a password request only if `password` is set.
- **run:** `username` set to a dummy value and no `password`, with
  `ssl: false`. Then try a password, and `ssl: "prefer"`, to see whether
  the connector ignores or refuses them.

### 3. How does the service name resolve? (docs + code, confirm by run)

- **docs:** PAM services are Tailscale Services. Grants name them as
  `svc:<name>` (`"dst": ["svc:production-database"]`). The PAM setup
  creates `tag:border0-managed` and an `autoApprovers` rule that lets
  connectors with that tag approve PAM services. Clients use "the name of
  the Tailscale PAM service as the hostname".
- **code:** `DialEgress` (`netd/egress.go`) already resolves a Service
  name. A bare name or FQDN that isn't a peer is looked up in the object's
  own netmap DNS extra records (`serviceVIP`). The dial goes ahead only if
  a peer in that netmap routes the VIP (`servicePeer`), which control
  arranges only for an approved host the caller has a grant to. Without
  that, the dial is refused with `peer_not_visible` ("service … has no host
  visible to this object"). Host DNS is never consulted. A PAM service
  name should therefore work as `PGHOST`, bare or as
  `<service>.<tailnet>.ts.net`, from the Worker, a plain-DO object and a
  facet object alike. Each one's own netmap decides.
- **run:** confirm that the connector advertises the VIP to tagged nodes,
  so that it appears in their netmap, and not only to users' devices.

### 4. Grants and preflight (docs + code)

- **docs:** the grant has `"dst": ["svc:<service>"]` (or `"*"` in the
  getting-started examples), `"ip": ["*"]`, and
  `"app": {"tailscale.com/cap/pam": [{"version": "v1", "permissions": {"database": {}}}]}`.
  Optional per-database rules (`allowed_databases`, `allowed_query_types`)
  and `max_session_duration_seconds` go inside `database`. Grants are
  additive.
- **code:** `tw deploy`'s preflight (`mgmt.Preflight`) checks only `tag:`,
  `autogroup:` and `*` entries in `tailnet.connects`. A `svc:` entry, or a
  bare name, is listed as unchecked. A `tag:` entry checks only the
  network part (`HasIPGrantPort`) and ignores `app` caps.
- **What to put in `connects` today:** `"svc:<service>:5432"`. Preflight
  leaves it unchecked, but smart placement still gets the target. A
  connector-tag entry (`"tag:border0-managed:5432"`) would be checked
  against the wrong destination: the grant names the Service, not the
  connector's tag.
- **Gap:** preflight could check a `svc:` entry: a grant from the
  workload's tags to that `svc:` name whose `ip` covers the port. For PAM
  it would also have to check for `tailscale.com/cap/pam` with `database`.
  This is a follow-up issue only if the run shows that PAM works for
  tagged nodes at all.

### 5. Attribution (run)

- **docs:** a session records "the Tailscale identity that initiated the
  session", "the source device" and "the source IP address". With
  recording on, the query log has each query, its database, duration,
  rows and errors.
- **Expected:** the identity is the workload's tag, or its client
  service account. The device is the workload node, or the facet object's
  own node. If so, facet objects that share a class tag share an
  identity but can be told apart by device name and IP. That matches what
  `tw audit` records per flow.
- **run:** compare the Sessions page with `tw audit` for the same flows.

### 6. TLS (docs)

- **docs:** the connector terminates the client's session and opens its
  own upstream connection. It "attempts to establish the connection
  between the connector and the upstream PostgreSQL server using TLS",
  and "falls back to a non-TLS connection" if the server doesn't support
  TLS. No upstream TLS options are documented.
- **So:** with the driver's TLS off, WireGuard covers tailworks to the
  connector, and the connector uses TLS upstream when the server offers
  it. A TLS-only (RDS-style) server is reached over TLS. The fallback
  means TLS upstream is opportunistic, not enforced. A server that doesn't
  offer TLS gets plaintext from the connector, with no setting
  documented to refuse that.
- **run:** confirm on the client leg that the connector accepts a
  non-TLS startup (no `SSLRequest`). This is part of question 2.

### 7. Revocation (code for tailworks and the packet filter; run for PAM)

- **tailworks (code):** an open egress socket is reset only on a kill,
  a redeploy, a teardown or the stall fence. A netmap change doesn't
  reset it.
- **Tailscale's packet filter (code):** the filter on the receiving node
  (the connector) checks only a flow's first packet against the grants.
  `wgengine/filter` accepts every inbound TCP non-SYN packet ("tcp
  non-syn", continuation of an existing session). Removing the grant
  therefore stops new connections (`peer_not_visible`, once the VIP
  leaves the object's netmap) but doesn't cut an established one.
- **PAM's connector (docs):** a session is ended when
  `max_session_duration_seconds` is reached, for database and SSH
  services only. The docs don't say what happens to an open session when
  a grant is removed or a by-request access window ends.
- **So:** unless the connector itself rechecks, a pooled connection (in a
  Durable Object, say) can outlive its grant. `max_session_duration_seconds`
  bounds it on PAM's side. On tailworks' side, closing sockets when the
  netmap no longer allows the destination would be new behaviour. It is
  not PAM-specific and needs a decision.
- **run:** remove the grant while a pooled connection is open, and record
  what the next query does on each side.

## What CI can run

None of this. It needs a Tailscale tailnet with the PAM beta, a
connector and a database behind it, and Headscale has no PAM. The run
below is a manual `e2e-real`-style check.

## The run, once the test tailnet has PAM

Prerequisites, set up by the maintainer in the admin console:

1. The PAM beta enabled on the test tailnet.
2. A connector (Linux or Docker), online, that can reach a Postgres 17.
   That can be a container next to it, or PAM's public sandbox if the
   connector can reach it.
3. A PAM PostgreSQL service on that connector with stored upstream
   credentials and session recording on. Tell the agent the service name.

The agent then does, on the test tailnet only:

- Adds the grant
  `{"src": ["tag:ttest"], "dst": ["svc:<service>"], "ip": ["*"], "app": {"tailscale.com/cap/pam": [{"version": "v1", "permissions": {"database": {}}}]}}`
  through the same policy API the e2e suites use, after backing up the
  policy.
- Deploys `hostd/testdata/apps/pgprobe` (tag `tag:ttest`) with
  `DATABASE_URL=postgres://<dummy-user>@<service>:5432/<db>?sslmode=disable`
  (no password, TLS off) and `"connects": ["svc:<service>:5432"]`. It runs
  the probe from the Worker, a facet object and a plain-DO object
  (questions 1–3). The upstream user needs `CREATE` on the database, as
  the probe creates a table.
- Repeats with a password set, and with the client's TLS set to prefer
  (question 2).
- Reads PAM's Sessions page (the maintainer, or an API if one exists)
  next to `tw audit` for the same flows (question 5).
- Removes the grant and records the refusal code from
  `ctx.tailnet.connect()`. Then removes it again while a pooled
  connection is open and runs another query (question 7).
- Restores the policy.

If it works: a "Postgres through Tailscale PAM" variant in
docs/recipes.md, a COMPAT.md note under `connect`, and issues for the
gaps in questions 4 and 7.

## Tests

- `make lint-docs test-docs` (docs-only branch).
