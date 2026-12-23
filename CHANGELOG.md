# Changelog

What changed in each tailworks release, newest first. This file is generated
from the release catalog (`internal/catalog/releases/`, written from the
fragments in `changes/released/`); don't edit it by hand. How versions
work and what may break: [docs/RELEASING.md](docs/RELEASING.md#versions).
What may run together, and how to upgrade:
[docs/upgrading.md](docs/upgrading.md).

## v0.10.0 (2026-12-23)

workerd 1.20261217.1.

### Breaking

#### headscale-min-0298

On Headscale, tailworks now requires v0.29.8 or later (it required v0.29).
`tw up --control=headscale` and `tw tenant add --control=headscale` read
the server's release from `GET /version` and refuse v0.29.7 and earlier
with `profile_unsupported`, and `tw doctor` fails its `api_key` check on
them. Mgmt doesn't check the version, so an install that is already
running keeps running. Those releases drop traffic between Tailscale
clients of different minor versions (#738), so a client one minor behind
tailworks' nodes can't reach your workloads. A development build that
reports no release number is still accepted.

Operator action: on Headscale v0.29.7 or earlier, upgrade Headscale to
v0.29.8 or later before you next run `tw up` or add a Headscale tenant.

### Security

#### egress-header-cap-1122

The clients that read answers from servers a tenant chooses now cap the
answer's headers instead of accepting net/http's default of 10 MiB (#1122,
the same class as #1115). A Worker's `fetch()` (to tailnet peers and the
internet) reads at most 1 MiB, the same cap as the ingress proxies. Over
it, the fetch gets `502 dial_failed` and the detail names the cap. Before,
a server the tenant runs could make every fetch in flight hold about
10 MiB in the hostd that every tenant on the host shares. Webhook
delivery, the exit node's DNS-over-HTTPS client and mgmt's calls to hosts
read at most 64 KiB; over it, the delivery or call fails. workerd's own
`fetch()` already refuses answer heads of a few hundred KiB, so Workers
see no change below that. `docs/limits.md` "Requests" and
`security/LEDGER.md` (`H-egress-answer-header-cap`) have the details.

Operator action: none.

### Upgrade actions

#### headscale-min-0298

On Headscale, tailworks now requires v0.29.8 or later (it required v0.29).
`tw up --control=headscale` and `tw tenant add --control=headscale` read
the server's release from `GET /version` and refuse v0.29.7 and earlier
with `profile_unsupported`, and `tw doctor` fails its `api_key` check on
them. Mgmt doesn't check the version, so an install that is already
running keeps running. Those releases drop traffic between Tailscale
clients of different minor versions (#738), so a client one minor behind
tailworks' nodes can't reach your workloads. A development build that
reports no release number is still accepted.

Operator action: on Headscale v0.29.7 or earlier, upgrade Headscale to
v0.29.8 or later before you next run `tw up` or add a Headscale tenant.

#### headscale-recheck-738

Headscale v0.29.8 fixed the known issue where Tailscale clients of
different minor versions (for example 1.104 and 1.106) couldn't open
connections to each other, so a 1.104 client couldn't reach tailworks
nodes. tailworks is now tested against Headscale v0.29.9, and the
stock-client gate also runs a client from the previous Tailscale minor.

Operator action: on Headscale, upgrade to v0.29.8 or later (tailworks now
requires it).

### Features

#### geoip-cf-315

Public (Funnel) requests can now get `request.cf` geolocation, as on
Cloudflare, from an IP geolocation database the host operator supplies
(#315): `tw-hostd -geoip-db <file.mmdb>` with DB-IP City Lite (`country`,
`region`, `city`, `latitude`, `longitude`, …), IPinfo Lite (`country`,
`continent`, `asn`, `asOrganization`) or MaxMind GeoLite2-City. It is
off by default, and tailworks ships no database; credit the vendor where
you show the data (docs/public-ingress.md#geolocation-for-public-requests).
The lookup runs on the host. Tailnet requests never get geo fields, and
`colo` is never set, so ported code can feature-detect them (#302,
docs/wrangler.md#requestcf).

#### install-skill-1128

Install by asking your coding agent: paste
`Read https://github.com/rosskukulinski/tailworks/releases/latest/download/INSTALL-SKILL.md and install tailworks on this machine.`
into Claude Code, Codex or another agent. The new `tw-install` skill, attached to every release as `INSTALL-SKILL.md`,
checks the platform, installs with npm or the signature-checked `get.sh`, runs `tw doctor` and a `tw dev --once`
smoke test, offers `tw agent setup`, and hands `tw up` to you: the agent never sees the OAuth client secret.
`tw agent setup` installs it like the other skills, and `tw agent show tw-install` prints it for re-checks and
upgrades. The core `tw` skill now lets an agent install tailworks when the user asked for it, through this skill only.

### Fixes

#### headscale-recheck-738

Headscale v0.29.8 fixed the known issue where Tailscale clients of
different minor versions (for example 1.104 and 1.106) couldn't open
connections to each other, so a 1.104 client couldn't reach tailworks
nodes. tailworks is now tested against Headscale v0.29.9, and the
stock-client gate also runs a client from the previous Tailscale minor.

Operator action: on Headscale, upgrade to v0.29.8 or later (tailworks now
requires it).

#### kill-push-timeout-1067

A kill on a loaded host is no longer reported as not pushed when it did
land (#1067). hostd answers mgmt's kill push only after workerd confirms
the in-process kill, which can take several seconds on a busy host, but
mgmt gave up on every push after 2 s. The kill push now has its own
timeout, 5 s by default, and other pushes keep 2 s. mgmt also logs a
`kill spans` line for each kill (load, store, push and post-push times),
like `mint spans`, so a slow kill shows where the time went.

Operator action: none.

## v0.9.0 (2026-12-22)

workerd 1.20261217.1.

### Breaking

#### node-microvm-972

Node.js apps (`"runtime": "node"`) now run in the microVM tier (issue
##972). With `"tier": "microvm"` in `tailworks.jsonc`, or a tenant whose
tier is microvm, the app runs in its own Firecracker VM (Linux with KVM) or
Virtualization.framework VM (macOS) on Node 24 LTS, which the guest image
now ships (the official nodejs.org build, pinned by sha256 in
`guest/inputs.sh`; the image grows by about 120 MB). The caller key and the
egress proxy stay on the host: hostd signs `x-tw-caller` before the request
enters the VM, and the app's `HTTP_PROXY` is hostd's proxy on the VM's
gateway, which resets every other connection, so a Node app in a microVM
reports `egress enforced` on every host. Its V8 heap is capped at 60% of
the guest's RAM (`-vm-mem-mib`, default 512 MiB), and `TW_DATA_DIR` is the
workload's encrypted volume. `node.listen: "unix"` and secrets are refused
in the tier. See `docs/node-tier.md` "In a microVM"; ADR-062 is amended.

Operator action: on a tenant whose tier is microvm (`tw tenant set
<tenant> --tier microvm`), Node apps used to run in the process tier
anyway; after the upgrade they run in microVMs when they next start. A
host without the microVM tier then refuses them (`tier_unavailable`), and
a Node app with secrets is refused (`secrets_unsupported_tier`): set
`"tier": "process"` in such an app's `tailworks.jsonc` to keep it where it
was. Upgrade the guest image with hostd (they ship together): an older
guest image has no Node.js, and hostd says so instead of booting it.

#### retire-mcp-pkg-536

`@tailworks/mcp` is retired and no longer published (issue #536). It has
been a re-export of `@tailworks/tailnet/mcp` since v0.7. To migrate, change
`@tailworks/mcp` to `@tailworks/tailnet/mcp` and `@tailworks/mcp/budget-do`
to `@tailworks/tailnet/mcp/budget-do`, then drop `@tailworks/mcp` from
`package.json`. The API, the `TwBudget` class name and its Durable Object
storage are unchanged. `tw deploy` and `tw dev` print this rename when a
build can't resolve `@tailworks/mcp`.

### Security

#### fix-audit-ingest-879

mgmt now annotates the host audit records it has reason to doubt instead
of taking them at face value (issue #879, from the December 2026 security
audit). A host may append records only about workloads it has been
assigned; one it was assigned earlier still may, and every host dates its
own records, so a host that had lost a workload could place signed,
chain-valid records anywhere in another host's timeline. Every such record
is still kept, chain and signature intact, with mgmt's note beside it:
`ingest.servedByStale` (and `assignedTo`, the host that holds the workload
now) when the host had lost the workload more than 60 s before the record
arrived, and `ingest.tsOriginal` with `tsClamp` when the record's time was
more than 60 s behind or 5 s ahead of mgmt's clock, or not a time, in which
case the record is indexed at the edge of that window. `GET /v1/audit` and
`tw audit --json` carry the note as `ingest`; `tw audit` and the console
show it as `⚠`. The note is mgmt's, outside the hashed body: chains verify
as before, and `raw` keeps the record as the host signed it.

Operator action: none. The migration adds a column to `audit` (empty by
default); records from before it carry no note.

#### fix-egress-policy-914

**Raw TCP sockets to the internet are now off unless the workload opts
in** (#914). A socket to a public address (stock `connect()` from
`cloudflare:sockets`, `ctx.tailnet.connect()`, `node:net`, or a Node app's
CONNECT to a port other than 80 and 443) is refused with
`tcp_egress_unavailable` (403, audited as `deny`) unless the workload's
`tailworks.jsonc` sets `tailnet.egress.tcp`: `true` (any destination
`tailnet.egress.internet` allows) or a list of `host[:port]` entries
(`["db.example.com:5432"]`; a socket must pass both settings). `fetch()`
is unchanged, and so are sockets to tailnet peers. TCP port 25 stays
refused unless a `tailnet.egress.internet` entry names it.

**New internet flows are capped per workload.** All of a workload's
objects together may open 200 new internet flows a second (`fetch()`
connections that aren't reused, sockets), in bursts of up to 1000; past
that a new flow is refused with `internet_flow_limit` (429) before DNS.
A refused flood is logged once and audited as one `deny` record per
episode, with the count, and every refusal is counted on the host's
`tw.platform.host.egress_refused`. Tailnet flows are not counted.

App authors: a workload that opens raw TCP sockets to the internet (an
internet database or cache through `connect()`, `node:net` or a driver)
needs `"tailnet": {"egress": {"tcp": ["db.example.com:5432"]}}` (or
`true`) in `tailworks.jsonc` and a redeploy, or its sockets fail once its
host runs this release: stock `connect()` sees "Network connection lost"
and `tw audit` shows `tcp_egress_unavailable`
(docs/tailworks-jsonc.md, "tailnet.egress.tcp").

Operator action: a bundle that sets `tailnet.egress.tcp` is placed only on
hosts that offer the `tcp-egress` feature (an older host would ignore the
key and allow every socket), so upgrade the hosts first. The flow cap's
default suits most workloads; to change it on a host, start tw-hostd with
`-internet-flow-rate <flows per second>` (the burst is 5x that; `-1` turns
the cap off). `tw up` machines use the default (docs/limits.md,
"Requests").

#### fix-error-catalog-1095-1096

mgmt no longer passes a host's own error code on to `/v1` when it proxies a
decision (`tw approve`, the admin UI's approvals; issue #1096). Before,
`POST …/approvals/{workflow}/{instance}` answered whatever code the host
running the Workflow, or the workload's code behind it, returned, with the
host's status and message: codes outside the `ErrorCode` enum, and text the
approver read. Now mgmt passes on only the decision path's codes, each at its
own status: `bad_request`, `cap_missing`, `no_identity`,
`approval_not_pending`, `unknown_object` as `404 not_found`, and
`upstream_unavailable` (new in `ErrorCode`, and a `503` response on that
route: the workload has no running instance on its host, and the approval
stays pending). Any other answer is `502 host_unavailable`, its message naming
the host's status and code but not its text. `tw` now escapes an error's
code, fix lines and trace ID as it did its message, and `tw approve` an
approval's status.

`docs/errors.md` has entries for the hostd, netd and SDK codes it lacked
(issue #1095): `bad_secret_name`, `capacity_exhausted`,
`container_not_running`, `container_running`, `container_start_failed`,
`create_not_admitted`, `exec_failed`, `header_too_large`, `not_listening`,
`not_public`, `payload_too_large`, `public_create_denied`,
`public_name_taken`, `public_request`, `quota_unavailable`,
`request_timeout`, `secrets_unsupported_tier` and `upgrade_not_allowed`.
`host_unavailable` is `502` from mgmt (the entry said `503 · cli`), and the
`no_logs` and `rate_limited` entries name every component that answers them.
A test that `make test-docs` runs now fails when a code mgmt, hostd, netd or
the SDK answers has no entry, or an entry has no When or Fix.

Operator action: none. A client generated from the spec that switches on
`ErrorCode` can now name `upstream_unavailable`.

#### fix-error-catalog-round2-1104

A decision on an approval no longer answers with whatever code the
workload's runtime gave back when it didn't take the decision (issue
##1104). On the workload's node (`POST /_tw/approvals/<workflow>/<instance>`)
and through mgmt (`tw approve`, the admin UI), the host now passes on only
the runtime's `bad_request`, `unknown_object` and `upstream_unavailable`,
with its message. Any other answer, including codes only the host's own
checks answer (`cap_missing`, `no_identity`, `approval_not_pending`), is
`503 upstream_unavailable` naming the runtime's status and code but not its
text, and the host's log keeps what the runtime said. The approval stays
pending, as before.

`docs/errors.md` has entries for `container_error` and
`intercept_unavailable`, the codes `ctx.container` throws or answers itself,
and its entries are in alphabetical order again. Its source column now
names hostd for `bootstrap_failed`, `identity_pending`, `killed`,
`unknown_store` and `unknown_workload`, and mgmt for `already_stopped`. The
test `make test-docs` runs also fails when an entry is out of order, or
doesn't name a component that answers its code.

ADR-029 is amended: the deploy preflight's name check is name ownership
(`409 public_name_owned`); whether MagicDNS renamed the public node is
checked by the host after the node joins (`public_name_taken`, an audit
record), never in the preflight.

Operator action: none.

#### fix-guest-privilege-bounds

In a microVM guest, workerd now runs as an unprivileged user (`workerd`,
uid 1000) instead of as root. tw-guestd, the guest's PID 1, stays root: it
alone reads the config drive (root-only once read), holds the
control-channel token and mounts the Durable Object volume, which it hands
to that user. Before, code that escaped V8 inside a guest was root in that
guest: it could read its own VM's control token, trace tw-guestd and forge
its VM's reports to the host. The VM boundary already kept it from the host
and from other tenants; this closes the in-guest step (issue #893). The
first start of a workload after the upgrade hands the files on its volume to
the new user, once.

tw-hostd also bounds what a guest can make it keep: at most 64 guest stage
timings of at most 64 bytes a name, and at most 64 guest connections waiting
for their first line at once (issue #894).

#### fix-host-channel-findings

Three fixes from the December 2026 audit's fuzzing of the host's channels
(issues #1013, #1021, #1036).

- **tw-vmhelper closes the descriptors of every packet it refuses.** A
  process with tw-hostd's uid could send the root helper an empty packet
  carrying file descriptors (`sendmsg(2)` allows it; Go's writers never
  send one). The helper read it as the peer hanging up and left the
  descriptors open, up to 16 per packet, for the life of the process.
  Both sides of the helper socket now parse and close a refused packet's
  descriptors first, and an empty packet with descriptors is refused as
  malformed instead of read as EOF (#1021). The SCM_RIGHTS parser also
  skips a control message whose length is not whole descriptors instead
  of panicking; the kernel never writes one, so this was not reachable
  from the socket (#1013).
- **A tenant's timestamps are bounded.** A tail event whose `time` (or a
  log line's or exception's `t`) was past the year 9999 made a request
  record that `encoding/json` refuses to write, and tw-hostd dropped it
  silently while counting the invocation in its metrics. Every timestamp
  the platform worker reports is now taken only within a day of the
  host's clock; otherwise the host's time (or the record's, for a log
  line or exception) stands in, so the record is always written. Should
  a record ever fail to encode anyway, it is counted in `tw.logs.dropped`
  and said once in the host's log (#1036).

Operator action: none.

#### fix-hostd-downgrade-886

`tw-hostd` now refuses an upgrade order for a release older than the one it
runs unless the order is marked as a downgrade (`409 downgrade_refused`), so
a wrong or compromised tw-mgmt can't roll a host back to a release with a
known bug (issue #886, audit finding security-dataplane SD-04). Versions
compare as `MAJOR.MINOR.PATCH`, a commit or `-dirty` suffix ignored; a host
whose version isn't a release version (a `dev` build) never refuses. mgmt
sets the mark only for a run started with the new `tw upgrade fleet
<version> --downgrade`, which also plans a step for hosts that run a newer
release than the target (a run without it skips them, as before, and the
plan now says that `--downgrade` would install it). A host's refusal pauses
the run at once with the host's reason, visible in `tw upgrade fleet
status`, and is audited as a `deny` with code `downgrade_refused`. On the
API, `UpgradeRequest`, `UpgradePlan` and `UpgradeRun` gain an optional
boolean `downgrade`, and the push order (`POST /v1/push/upgrade`) carries
`downgrade: true` for such a run.

Operator action: none for an upgrade. To roll hosts back to an older
release, roll tw-mgmt back first (`tw upgrade rollback` on its machine, or
your deployment system), then `tw upgrade fleet <version> --downgrade`;
`tw upgrade fleet <version>` alone skips the newer hosts, as it did before.
A tw-mgmt from before this release never sets the mark, so a new host under
an old mgmt takes upgrades as before and refuses only downgrades.

#### fix-mgmt-bundle-readers-1005

tw-mgmt now reads a deployment bundle's `tailworks.jsonc` and
`wrangler.jsonc` / `wrangler.json` from the bundle's root only, which is
where hosts read them. Before, it took the shallowest file with that name
anywhere in the tar (for example `app/tailworks.jsonc`). It could then
place, fence and schedule crons for a config that hosts never ran. mgmt
also now checks the tar the way hosts unpack it. A bundle with an
escaping or absolute path, a backslash or control character in a name, a
symlink or another non-regular entry, or more than the bundle size limit
is refused with `400 bad_bundle` at deploy and dry run. Before, mgmt
accepted the deploy and it then failed on every host. Bundles built by
`tw deploy` are unaffected: it writes the config files at the root.

#### fix-mgmt-gates-pool

tw-mgmt's bound on concurrent API requests from non-host tailnet callers
(256 by default, `-api-inflight`) is now shared fairly: one caller (WhoIs
node) may have at most a quarter of it in flight (64 by default), so a
tenant admin's script or an MCP client that keeps slow requests open no
longer holds every slot while the operator's requests get `429
rate_limited`. The new `-api-inflight-per-caller` flag sets the share (0: a
quarter of `-api-inflight`; -1: off). Hosts are outside both bounds, as
before.

The role gate for a host's own `/v1/hosts/{id}` routes now reads the host
ID the way the router binds it (the escaped path segment, then unescaped),
as the tenant-admin gate already did, so an encoded `/` in the ID is
refused `403 forbidden` by the gate instead of reaching the handler as a
lookup of a name no host can have.

Operator action: a single automation node that runs more than 64 concurrent
mgmt API requests now gets `429 rate_limited` for the excess; raise
`-api-inflight-per-caller` (or `-api-inflight`) for it.

#### fix-mgmt-jsonc-bounds-1062

mgmt reads a deploy bundle's `tailworks.jsonc` and `wrangler.jsonc` with
the same bounded reader as hosts, so a config over 1 MiB, or with more than
100000 `[` and `{` characters, is refused with `400 bad_bundle` naming the
file and the limit, before it is parsed (issue #1062). Before, mgmt parsed
these files without a bound: a `tailworks.jsonc` of a million nested `[`
overflowed the stack and killed the mgmt process at `tw deploy` (or a dry
run), and a large flat config made it allocate about 200 times the file's
size. Anyone allowed to deploy to a tenant could do this. Hosts refuse such
configs since v0.9.0, so this refuses nothing a current host would run.

#### fix-netd-public-hardening

Two hardenings of netd from the December 2026 security audit (#883, #884).

- **Public error bodies name nothing on the host.** A Funnel client whose
  request hit a platform error (the workload down, its host fenced, the
  ingress socket missing) used to get the error's full detail: the ingress
  socket path under the state directory (on macOS, the operator's login),
  the workload name, the stall reason. It now gets a fixed
  `upstream_unavailable` body; the detail goes to the host's log (one line
  per 10 s per public node for the same error). Tailnet callers still get
  the full detail. A Worker's own 5xx responses pass through unchanged.
- **The SSRF guard follows the host's addresses.** The "address of this
  host" check of both internet egress paths (Workers' `fetch()`, containers'
  `enableInternet`) read the host's interface addresses once at start. An
  address acquired later (an IPv6 temporary address, a DHCP renewal, a VPN
  coming up) was dialable until restart. netd now re-reads them every 30 s
  and on every link change; the container egress proxy asks on each check.

Operator action: none.

#### fix-public-ingress-headers

Two fixes to netd's public (Funnel) ingress from the December 2026 security
audit (#1031, #1032; both Low).

- **A client could remove the headers netd stamps.** The reverse proxy
  between netd and hostd drops every header a request's `Connection:`
  header names (RFC 7230), after netd had set its own `CF-Connecting-IP`,
  `x-tw-cf` and `x-tw-object`. A public request with `Connection:
  CF-Connecting-IP` reached the workload without the client-IP header
  (`X-Forwarded-For` and `cf.tailscale.requester.ip` still carried it);
  naming `x-tw-cf` or `x-tw-object` only made hostd refuse the request.
  netd now puts its stamped headers back after the proxy's removal, as it
  already did for `X-Forwarded-*`. Nothing could be injected, only removed.
- **Upgrade decision by RFC 7230.** netd treated an `Upgrade:` header or a
  `Connection: upgrade` token on its own as a protocol upgrade, where the
  proxy and the workload need both. On a route listed in `upgrade`, such a
  plain request skipped the request timeout (`timeoutSeconds`) and could be
  held open for the upgrade lifetime (an hour by default) instead; on any
  other route it was refused `403 upgrade_not_allowed` although it could
  never have upgraded. A request is now an upgrade only when it carries
  both `Connection: upgrade` and a non-empty `Upgrade` header; either one
  alone (including `Connection: upgrade` without an `Upgrade` header) is an
  ordinary request with the ordinary timeout.

Operator action: none.

#### fix-publicspec-tsafe

A `public.routes` pattern in `tailworks.jsonc` is now refused when it holds
a control character (a byte below 0x20, or 0x7f); `tw deploy`, tw-mgmt's
deploy gate and tw-hostd's bundle parser all share the check. Before, such a
pattern was accepted and `tw deploy` printed it raw, so a route like
`"/a\u001b[2J"` could clear or recolour the terminal of whoever deployed or
inspected the app. The public URL and routes on `tw deploy`'s public line,
`tw expose names`, `tw image public add|ls`, `tw telemetry show` and the
approvers note of `tw policy` now print every control, bidi and C1
character escaped, as `tw ls`, `tw audit` and `tw status` already did
(issue #887).

#### fix-redirects-capture-offsite-1007

A `_redirects` rule whose path destination starts with a placeholder (for
example `/docs/* /:splat 302`) could redirect off-site: a request with an
empty segment, such as `/docs//evil.example/x`, got `Location:
//evil.example/x`, a protocol-relative URL. The asset router now collapses
runs of `/` and `\` in a path destination's path part after filling in the
placeholders, as Cloudflare does, so that request redirects to
`/evil.example/x`. External (`https://`) destinations are unchanged.

#### fix-release-artifact-path

tw-mgmt now checks the version and file name of a release artifact
(`GET`/`PUT /v1/releases/{version}/artifacts/{name}`) against the shapes the
API spec allows, refuses anything else with `400 bad_request` (audited as a
`deny`, code `release_artifact_path`), and opens the file through the
release directory only. Before this the spec's patterns were not enforced
at runtime, so a registered host could read files outside the release
directory that tw-mgmt can read, its state directory included, and an admin
could write files there.

Operator action: if you registered hosts you do not fully control, treat
tw-mgmt's state directory as having been readable by them until you
upgrade: rotate each tenant's mint credential (INSTALL.md, "To rotate or
upgrade the client"), expire tw-mgmt's node key in the Tailscale admin
console and run `tw up` again, and change the values of Worker secrets that
matter. There is no command to rotate the custody key yet; a copy of the
state directory decrypts the secrets sealed with it.

#### fix-response-header-cap-1115

hostd now reads at most 1 MiB of the response headers in an app's answer,
the status line included (issue #1115). The cap covers a Worker's,
Durable Object's, microVM's or Node app's answer to its caller, and a
container's answer to `ctx.container.getTcpPort(port).fetch()`. Before, it
read up to 10 MiB for every request in flight, so one tenant could make the
hostd that serves every tenant on the host hold that much memory per
request it kept open. An answer over the cap is not passed on: the caller
gets `503 upstream_unavailable`, and its detail names the cap. For a
container, that replaces `not_listening`, because the container did
answer. The cap is listed in `docs/limits.md`.

Operator action: none.

#### fix-socket-scan-960

The shared-host socket scan behind `tw doctor`'s `host_sockets` row, `tw
tenant add` and tw-hostd's refusal of a second tenant now accounts for the
root microVM helper's socket, `/run/tailworks/vmhelper.sock`, the way it
does the system tailscaled's. `tw doctor` names it with its mode: info
while every workload is denied AF_UNIX, a warning when the host has no
Landlock sandbox or a Node app listens on a unix socket. In those two
cases a host set up for the microVM tier serves one tenant's process-tier
workloads only, unless started with `tw up --insecure-shared-host`. The
helper already refuses a sandboxed peer whatever its uid; this is the
detection half.

#### fix-v1-schema-validation

mgmt now enforces `api/openapi.yaml` on every `/v1` and `/mcp` request
before any handler runs (issues #970 and #1045). The generated server bound
parameters as plain strings and each handler's own decode was the whole
check, so the spec's path and query parameter patterns, enums and bounds,
`required` fields and `additionalProperties: false` were documentation: a
request the spec forbids could reach a handler, be accepted with its
unknown fields silently dropped, or be refused with a code the spec did not
list. The request validator (kin-openapi, compiled once at startup) now
answers such a request `400 bad_request`, with a message naming the
parameter (`parameter "limit" in query: minimum: got 0, want 1`) or the body
path (`request body at "/tiers": property "tiers" is missing`), never the
value. It runs after authentication and the role gate, so a caller the gates
refuse still learns nothing from it. A JSON body needs its `Content-Type`
(`application/json`, or `application/merge-patch+json` for PATCH), as every
shipped client sends. Two bodies are not schema-checked, their parameters
are: the release artifact upload (raw bytes) and the stores' journal append,
the hot write path, whose handler enforces its own limits (checking a 1 MiB
append would cost a third of the handler's time). `Host.tiers` is never
`null`, and the four operations that proxy to a host (`GetWorkloadLogs`,
`DecideApproval`, `QueryD1`, `ExportD1`) list their `502 host_unavailable`.

Operator action: none for `tw`, hostd and the console, which already send
spec-valid requests. A hand-written client that sent a field the spec does
not know, a wrong-case field name, an out-of-range value or a JSON body
without a `Content-Type` now gets `400 bad_request` telling it what was
wrong; a few inputs the spec forbids that used to get a handler's own code
(`immutable_field` for a tenant patch of `tailnet`, `mint_mode_removed` for
`wifClientID`, `release_artifact_path`) are refused as `bad_request` before
the handler. A journal append keeps its handler's `store_limit`.

#### fix-vmhelper-hardening

The microVM tier's root helper (`tw-vmhelper`) now bounds what a
connection can cost it. Its socket is open to every local user (the peer
uid is what authorizes), and before this a connection that sent nothing
held a goroutine and a 1 MiB buffer for as long as it liked, with no cap on
how many; the helper reads a request into a 64 KiB buffer only once a
packet has arrived, drops an authorized connection that sends nothing for
ten seconds, serves at most `maxConns` connections at once (default
`maxVMs` + 64, in `/etc/tailworks/vmhelper.json`; the next gets a
`capacity` refusal) and answers a refused uid at most eight at a time. Two
hardening fixes ride along: a volume whose VM exits while it is being
attached is released instead of staying busy until the helper restarts,
and every file the helper opens as root under a VM's chroot (which the
jailed VMM owns) is opened without following symlinks and checked to be
the VMM's own regular file, socket or the helper's device node first.

Operator action: on a Linux host set up for the microVM tier, run `sudo
~/.tailworks/bin/tw host setup --microvm` again after upgrading. `tw
upgrade` does not replace the root-owned helper, and the helper protocol is
unchanged, so `tw doctor` does not ask for it.

#### fix-vmhelper-sandboxed-peer

The microVM tier's root helper (`tw-vmhelper`) now refuses a connection
from a sandboxed workload process, whatever uid it runs as, and decides
whether a peer may use it before it reads a request from it. Before, the
helper authorized a connection by peer uid alone, after reading the first
request; process-tier workloads run as the tailworks user, so a workload
process that could open a unix socket was authorized as if it were
tw-hostd. What it could then do was bounded by the helper's per-request
checks: the microVM tier's availability on that host and tw-hostd's warm
base snapshots, not another tenant's VM, volume or key. A refused `tw
doctor` or `tw host setup` now reads the helper's reason instead of a
connection reset.

Operator action: on a Linux host set up for the microVM tier, run `sudo
~/.tailworks/bin/tw host setup --microvm` again after upgrading. `tw
upgrade` does not replace the root-owned helper, and the helper protocol is
unchanged, so `tw doctor` does not ask for it.

#### fix-webhook-ssrf-878

Tenants' notification webhooks (`tw notify`) can no longer reach the
operator's network through mgmt (issue #878). A tenant admin picks the
webhook URL and `tw notify test` reports the outcome at once, so mgmt
was a proxy and a port scanner into the mgmt machine's LAN (RFC 1918,
ULA), its own interface addresses and its own API on its tailnet node;
only loopback and link-local addresses were refused. Now a webhook
reaches a public internet address over the host's network, or a tailnet
node other than mgmt's own through mgmt's node; everything else
(loopback, private, link-local, CGNAT and reserved ranges, the machine's
own addresses) is refused before any connection, on the address actually
dialled, with the same classifier as Workers' internet egress. A tailnet
name or address is resolved by mgmt's own node and dialled through it
only: tsnet's dial falls back to host DNS and the host's network for a
name or address that is no peer. mgmt's own node, including a replica's
Tailscale Service address, and `100.100.100.100` are never a target. A
name under the tailnet's MagicDNS suffix (on another control server, a
Headscale `base_domain`) is a tailnet name too, like a one-label or
`*.ts.net` name. A refused webhook's `tw notify test` and audit record
say `refused by policy`, one message whatever the name resolved to (the
address and the reason are in mgmt's log); any other failure is reported
as before. The REST API's description of the policy is updated (no field
changed).

Operator action: a webhook on your LAN or on the mgmt machine itself
(`http://192.168.1.20:8080/hook`, `http://127.0.0.1:…`, or the mgmt
machine's own Tailscale name or address) is no longer delivered after the
upgrade (`tw notify test` says `refused by policy`). Allow its network
once: `tw up --webhook-allow 192.168.1.0/24` (CIDRs or addresses,
comma-separated; saved in tw.json), or `tw-mgmt -webhook-allow` for a
separately run mgmt. Name a LAN notifier by IP or by a dotted name; a
one-label name is looked up as a tailnet name. Hosts added with `tw host
add` are unaffected.

#### fz-publicip-921-930

Internet egress (Workers' `fetch()` and containers' `enableInternet`) now
refuses Azure's wire server `168.63.129.16`, a cloud metadata endpoint on a
public address that the range-based SSRF guard let through (issue #921).

A `tailnet.egress.internet` entry that is an IPv6 address with a zone
(`fe80::1%eth0`) now fails the deploy, and a list deployed before this
skips such an entry instead of allowing the address without its zone
(issue #930).

### Upgrade actions

#### bump-workerd-20261217

The pinned workerd moves from 1.20261208.1 to 1.20261217.1, which carries
V8 16.0.141.12 (Chrome 160).

Workerd changes apps may notice:

- Durable Object alarms: `sync()` waits for an alarm that was moved later to be
  scheduled, and an abandoned alarm waits for pending commits.
- Hibernatable WebSockets drain their queued sends and closes after
  hibernating. A clean closing handshake no longer reports a spurious error.
- A JS RPC method that throws no longer triggers a spurious hang abort.
- `node:*` compatibility fixes, including `crypto.randomUUIDv7()`,
  `stream/consumers` `bytes()`, and a `URLPattern` export from `node:url`.

`enable_abortsignal_rpc` is no longer experimental, and becomes the default
on compatibility dates from 2027-01-12. `import_defer` and `udp_egress` are
new experimental flags. tailworks refuses them like the other experimental
flags, so a Worker still can't send UDP. The Pyodide bundles are unchanged.
Apps don't need changes.

`workerd --version` now prints the V8 version on a second line. `tw doctor`
shows both on one line.

Operator action: workerd moves to 1.20261217.1.

#### fix-egress-policy-914

**Raw TCP sockets to the internet are now off unless the workload opts
in** (#914). A socket to a public address (stock `connect()` from
`cloudflare:sockets`, `ctx.tailnet.connect()`, `node:net`, or a Node app's
CONNECT to a port other than 80 and 443) is refused with
`tcp_egress_unavailable` (403, audited as `deny`) unless the workload's
`tailworks.jsonc` sets `tailnet.egress.tcp`: `true` (any destination
`tailnet.egress.internet` allows) or a list of `host[:port]` entries
(`["db.example.com:5432"]`; a socket must pass both settings). `fetch()`
is unchanged, and so are sockets to tailnet peers. TCP port 25 stays
refused unless a `tailnet.egress.internet` entry names it.

**New internet flows are capped per workload.** All of a workload's
objects together may open 200 new internet flows a second (`fetch()`
connections that aren't reused, sockets), in bursts of up to 1000; past
that a new flow is refused with `internet_flow_limit` (429) before DNS.
A refused flood is logged once and audited as one `deny` record per
episode, with the count, and every refusal is counted on the host's
`tw.platform.host.egress_refused`. Tailnet flows are not counted.

App authors: a workload that opens raw TCP sockets to the internet (an
internet database or cache through `connect()`, `node:net` or a driver)
needs `"tailnet": {"egress": {"tcp": ["db.example.com:5432"]}}` (or
`true`) in `tailworks.jsonc` and a redeploy, or its sockets fail once its
host runs this release: stock `connect()` sees "Network connection lost"
and `tw audit` shows `tcp_egress_unavailable`
(docs/tailworks-jsonc.md, "tailnet.egress.tcp").

Operator action: a bundle that sets `tailnet.egress.tcp` is placed only on
hosts that offer the `tcp-egress` feature (an older host would ignore the
key and allow every socket), so upgrade the hosts first. The flow cap's
default suits most workloads; to change it on a host, start tw-hostd with
`-internet-flow-rate <flows per second>` (the burst is 5x that; `-1` turns
the cap off). `tw up` machines use the default (docs/limits.md,
"Requests").

#### fix-mgmt-gates-pool

tw-mgmt's bound on concurrent API requests from non-host tailnet callers
(256 by default, `-api-inflight`) is now shared fairly: one caller (WhoIs
node) may have at most a quarter of it in flight (64 by default), so a
tenant admin's script or an MCP client that keeps slow requests open no
longer holds every slot while the operator's requests get `429
rate_limited`. The new `-api-inflight-per-caller` flag sets the share (0: a
quarter of `-api-inflight`; -1: off). Hosts are outside both bounds, as
before.

The role gate for a host's own `/v1/hosts/{id}` routes now reads the host
ID the way the router binds it (the escaped path segment, then unescaped),
as the tenant-admin gate already did, so an encoded `/` in the ID is
refused `403 forbidden` by the gate instead of reaching the handler as a
lookup of a name no host can have.

Operator action: a single automation node that runs more than 64 concurrent
mgmt API requests now gets `429 rate_limited` for the excess; raise
`-api-inflight-per-caller` (or `-api-inflight`) for it.

#### fix-release-artifact-path

tw-mgmt now checks the version and file name of a release artifact
(`GET`/`PUT /v1/releases/{version}/artifacts/{name}`) against the shapes the
API spec allows, refuses anything else with `400 bad_request` (audited as a
`deny`, code `release_artifact_path`), and opens the file through the
release directory only. Before this the spec's patterns were not enforced
at runtime, so a registered host could read files outside the release
directory that tw-mgmt can read, its state directory included, and an admin
could write files there.

Operator action: if you registered hosts you do not fully control, treat
tw-mgmt's state directory as having been readable by them until you
upgrade: rotate each tenant's mint credential (INSTALL.md, "To rotate or
upgrade the client"), expire tw-mgmt's node key in the Tailscale admin
console and run `tw up` again, and change the values of Worker secrets that
matter. There is no command to rotate the custody key yet; a copy of the
state directory decrypts the secrets sealed with it.

#### fix-supply-chain-scripts

Release supply chain, from the December 2026 audit (#885, #888, #889, #890).

- **`install.sh` refuses a signed release it can't check.** Without
  `ssh-keygen` (OpenSSH) it used to warn and install; now it stops with the
  same message as `get.sh`, and `--allow-unsigned` installs anyway. `tw
  upgrade` and a host's self-upgrade verify the signature in Go before they
  run `install.sh`, so on a machine without `ssh-keygen` they pass it
  `--allow-unsigned` themselves and keep working.
- **Build provenance.** Every release tarball and the release's
  `SHA256SUMS` carry a GitHub build provenance attestation next to the SSH
  signature: `gh attestation verify SHA256SUMS -R rosskukulinski/tailworks`
  (INSTALL.md, "Verify a release"). The arm64 sandbox rebuilds published to
  ghcr.io get one too.
- The e2e container image's base images are pinned by digest and watched by
  Dependabot; `scripts/check-secrets.sh` also flags private keys and GitHub,
  AWS, npm and Slack tokens.

Operator action: a machine that installs release tarballs by hand with
`install.sh` needs OpenSSH's `ssh-keygen` (it already did for `get.sh`), or
`--allow-unsigned`.

#### fix-vmhelper-hardening

The microVM tier's root helper (`tw-vmhelper`) now bounds what a
connection can cost it. Its socket is open to every local user (the peer
uid is what authorizes), and before this a connection that sent nothing
held a goroutine and a 1 MiB buffer for as long as it liked, with no cap on
how many; the helper reads a request into a 64 KiB buffer only once a
packet has arrived, drops an authorized connection that sends nothing for
ten seconds, serves at most `maxConns` connections at once (default
`maxVMs` + 64, in `/etc/tailworks/vmhelper.json`; the next gets a
`capacity` refusal) and answers a refused uid at most eight at a time. Two
hardening fixes ride along: a volume whose VM exits while it is being
attached is released instead of staying busy until the helper restarts,
and every file the helper opens as root under a VM's chroot (which the
jailed VMM owns) is opened without following symlinks and checked to be
the VMM's own regular file, socket or the helper's device node first.

Operator action: on a Linux host set up for the microVM tier, run `sudo
~/.tailworks/bin/tw host setup --microvm` again after upgrading. `tw
upgrade` does not replace the root-owned helper, and the helper protocol is
unchanged, so `tw doctor` does not ask for it.

#### fix-vmhelper-sandboxed-peer

The microVM tier's root helper (`tw-vmhelper`) now refuses a connection
from a sandboxed workload process, whatever uid it runs as, and decides
whether a peer may use it before it reads a request from it. Before, the
helper authorized a connection by peer uid alone, after reading the first
request; process-tier workloads run as the tailworks user, so a workload
process that could open a unix socket was authorized as if it were
tw-hostd. What it could then do was bounded by the helper's per-request
checks: the microVM tier's availability on that host and tw-hostd's warm
base snapshots, not another tenant's VM, volume or key. A refused `tw
doctor` or `tw host setup` now reads the helper's reason instead of a
connection reset.

Operator action: on a Linux host set up for the microVM tier, run `sudo
~/.tailworks/bin/tw host setup --microvm` again after upgrading. `tw
upgrade` does not replace the root-owned helper, and the helper protocol is
unchanged, so `tw doctor` does not ask for it.

#### fix-webhook-ssrf-878

Tenants' notification webhooks (`tw notify`) can no longer reach the
operator's network through mgmt (issue #878). A tenant admin picks the
webhook URL and `tw notify test` reports the outcome at once, so mgmt
was a proxy and a port scanner into the mgmt machine's LAN (RFC 1918,
ULA), its own interface addresses and its own API on its tailnet node;
only loopback and link-local addresses were refused. Now a webhook
reaches a public internet address over the host's network, or a tailnet
node other than mgmt's own through mgmt's node; everything else
(loopback, private, link-local, CGNAT and reserved ranges, the machine's
own addresses) is refused before any connection, on the address actually
dialled, with the same classifier as Workers' internet egress. A tailnet
name or address is resolved by mgmt's own node and dialled through it
only: tsnet's dial falls back to host DNS and the host's network for a
name or address that is no peer. mgmt's own node, including a replica's
Tailscale Service address, and `100.100.100.100` are never a target. A
name under the tailnet's MagicDNS suffix (on another control server, a
Headscale `base_domain`) is a tailnet name too, like a one-label or
`*.ts.net` name. A refused webhook's `tw notify test` and audit record
say `refused by policy`, one message whatever the name resolved to (the
address and the reason are in mgmt's log); any other failure is reported
as before. The REST API's description of the policy is updated (no field
changed).

Operator action: a webhook on your LAN or on the mgmt machine itself
(`http://192.168.1.20:8080/hook`, `http://127.0.0.1:…`, or the mgmt
machine's own Tailscale name or address) is no longer delivered after the
upgrade (`tw notify test` says `refused by policy`). Allow its network
once: `tw up --webhook-allow 192.168.1.0/24` (CIDRs or addresses,
comma-separated; saved in tw.json), or `tw-mgmt -webhook-allow` for a
separately run mgmt. Name a LAN notifier by IP or by a dotted name; a
one-label name is looked up as a tailnet name. Hosts added with `tw host
add` are unaffected.

#### host-ls-836-837

`tw host ls` replaces the LIVE column, which counted ready objects and read
as a contradiction next to a STATUS of `live`, with WORKLOADS: the host's
active deployments (`active`, `starting` or `crashloop`). hostd reports the
count in its heartbeat; mgmt counts the reported deployments for an older
hostd. The ready-object count stays available as `liveNodes` in `--json`
and in `tw status`'s capacity line. `tw status` on a linked machine prints
each host's workloads next to its live nodes.

The host embedded in the mgmt process (single-process `tw up`) now shows
`(embedded in mgmt)` in the NODE column instead of a blank cell, and the
hosts API and `tw host ls --json` mark it with `"embedded": true`. Its
`nodeID` and `dnsName` stay empty: it has no node of its own.

#### node-microvm-972

Node.js apps (`"runtime": "node"`) now run in the microVM tier (issue
##972). With `"tier": "microvm"` in `tailworks.jsonc`, or a tenant whose
tier is microvm, the app runs in its own Firecracker VM (Linux with KVM) or
Virtualization.framework VM (macOS) on Node 24 LTS, which the guest image
now ships (the official nodejs.org build, pinned by sha256 in
`guest/inputs.sh`; the image grows by about 120 MB). The caller key and the
egress proxy stay on the host: hostd signs `x-tw-caller` before the request
enters the VM, and the app's `HTTP_PROXY` is hostd's proxy on the VM's
gateway, which resets every other connection, so a Node app in a microVM
reports `egress enforced` on every host. Its V8 heap is capped at 60% of
the guest's RAM (`-vm-mem-mib`, default 512 MiB), and `TW_DATA_DIR` is the
workload's encrypted volume. `node.listen: "unix"` and secrets are refused
in the tier. See `docs/node-tier.md` "In a microVM"; ADR-062 is amended.

Operator action: on a tenant whose tier is microvm (`tw tenant set
<tenant> --tier microvm`), Node apps used to run in the process tier
anyway; after the upgrade they run in microVMs when they next start. A
host without the microVM tier then refuses them (`tier_unavailable`), and
a Node app with secrets is refused (`secrets_unsupported_tier`): set
`"tier": "process"` in such an app's `tailworks.jsonc` to keep it where it
was. Upgrade the guest image with hostd (they ship together): an older
guest image has no Node.js, and hostd says so instead of booting it.

### Features

#### arch-heartbeat-fanin

The control plane's heartbeat load no longer grows with what a host runs
(issue #898). A host's heartbeat used to cost mgmt one store statement
per deployment for its status, one per lease to renew it, and then, every
second, a listing of its assignments that read one lease per deployment
and several rows more: 17 statements a second for a host with one
workload, 80 with ten. A heartbeat is now 10 statements whatever the host
runs (its statuses in one, its lease renewals in one), and it answers an
`assignmentsVersion` that changes exactly when the host's assignments do,
so a host lists them only then, every 10 heartbeats as a safety net, and
when a push or a failed heartbeat asks. Looking a host up by its tailnet
node is one indexed read instead of a scan of every host. Two indexes are
added (`hosts(node_id)`, `deployments(host_id, created_at)`).
`docs/limits.md` "Control plane" has the measurements, `make bench` runs
them, and `GET /metrics` counts the listings
(`tw_platform_assignments_lists_total`).

Operator action: none. Upgrade mgmt first, as always: a host from before
this release lists its assignments every heartbeat, as it did; a new host
against an older mgmt does the same.

#### arch-platform-alerts-903

The example Prometheus alert rules (`deploy/observability/alerts.yaml`)
now cover every platform event the December audit found poll-only (issue
##903): a fenced host, a broken audit chain, clock skew, a crash loop and
version skew, next to a stale host, replicas that disagree, failed lease
renewals, an audit backlog and dropped telemetry. Each threshold follows a
timing constant of the platform (ADR-028 "Timing relations") and
`docs/observability.md` "Alert rules" has one row per rule: what it means,
the threshold and why, what to do. Two metrics are added so the rules have
something to read: `tw_platform_audit_chain_ok{tw_audit_chain}` (the last
verification's verdict per chain) and `tw_platform_hosts_skewed`
(registered hosts outside the version window). The crash-loop rule now
reads hostd's own `crashloop` status, so it keeps firing once the restart
backoff reaches its 5 min cap, and `TailworksRestarts` catches a workload
that fails between runs too long to count as a loop. A test keeps every
rule on metrics the registries export and the docs table complete.

Operator action: none. If you copied the earlier `alerts.yaml`, take the
new one: `TailworksHostStale` reads `max` instead of `sum` (a cluster with
several mgmt replicas multiplied the count), `TailworksAuditBacklog`'s
host threshold is one flush batch (1000 records) instead of 100, and
`TailworksCrashLoop` reads `tw_workloads{tw_workload_status="crashloop"}`.

#### arch-platform-slis

`GET /metrics` now carries the platform's own health as `tw.platform.*`
(issue #901), next to the tenant-facing metrics. On mgmt: host heartbeats
(rate, duration histogram, lease renewals that failed), store statement
latency and errors by verb and table, hosts by status, live objects by
status, reaper kills by reason, pending device deletes, the audit outbox
depth and chain appends, the store clock offset and sync age, live
replicas, and API error responses by code (`version_skew` among them). On
hostd: the heartbeat's age, a fenced flag, workload process restarts and
pending audit records. Counters end in `_total`, durations in `_seconds`,
conditions are `0`/`1` gauges, so alert rules read naturally; every metric
is in `docs/observability.md`.

A `-local-dev` mgmt also answers `GET /metrics` on its unix socket (host
token required, as for every request on it), the way hostd's operator
socket does, so `tw dev` and the test suites can scrape a mgmt that has no
tailnet node. Port 9464 on the tailnet node is unchanged.

#### arch-reaper

One mgmt replica at a time runs the reaper (TTL expiry, sub-agents of a dead parent, pool nodes that never joined), under the store lease `reaper`; the others skip, and take over within three reap intervals if it stops. A pass reads only live objects, through a new `(status, created_at, id)` index on `objects`, and classifies them in one query instead of a lookup per sub-agent.

The reaper now has a blast-radius cap: a reap reason that applies to more than 100 live objects in one pass (`tw-mgmt -reap-max-kills`; -1 for no cap) is halted instead of killed. The refusal is logged, recorded as a `reap_halted` audit record, and shown by `tw status` and `GET /v1/status` (`reaper`) until an operator kills those objects or raises the cap. `tw.platform.objects` is now counted on every reaper tick rather than taken from the pass.

Operator action: none. The migration adds an index; the new flag defaults to 100.

#### arch-store-checks

mgmt's store is checked before it is served (issues #906, #907).

- **SQLite integrity check on open.** tw-mgmt runs SQLite's
  `PRAGMA integrity_check` (`quick_check` on a database over 64 MiB) every
  time it opens `mgmt.db`, and refuses to start on a damaged file with
  `store_corrupt`, which names what SQLite found and how to restore a
  backup, instead of serving a database that fails at the first read or
  write to reach the bad page. `tw restore` refuses a backup that fails
  it the same way.
- **`tw doctor` `store_integrity`.** The same check on a read-only
  connection, so it runs next to a serving mgmt; on Postgres, which has
  no such check, a connection and clock probe.
- tw-mgmt logs at start which store it runs on and, as a warning, any
  optional store capability it lacks (each one is a feature that would
  otherwise be silently off).

Operator action: none. The check reads the whole database once per
start; a store that fails it was already damaged, so restore a backup
([docs/errors.md](docs/errors.md#store_corrupt)).

#### do-storage-lifecycle-834

Durable Object storage no longer leaks on hosts (issue #834).

- **Stale copies are deleted.** When a workload's lease moves to another
  host, the old host's copy of its Durable Object storage can never be
  served again (#565). Hosts now report, every few minutes, the copies
  they hold for workloads not assigned to them, and mgmt tells them which
  ones the lease has left; the host deletes those (`do/`, `do.img`,
  `do.epoch`). The copy on the host that ran the workload last is kept, so
  `tw undeploy` then a deploy again on the same host still resumes its
  state (#577). With DO replication the local copy is only a cache, and
  the bucket is not touched.
- **`tw undeploy <workload> --purge-storage`** deletes a workload's
  Durable Object storage on every host that ran it (and its replicated
  data in the DO bucket), and keeps everything else: deployment history,
  stores, queues and secrets (`--forget` deletes those too). It undeploys
  the workload first if it still runs and asks first (`--yes` skips the
  prompt, and is required without a terminal). A host that is offline
  does it when it comes back. The API is
  `DELETE /v1/tenants/{id}/workloads/{workload}/storage`
  (`409 workload_running` while it runs), audited
  `workload_storage_purge`. A deploy of the workload waits until the live
  hosts have deleted the storage (`409 storage_purging` after 20 s).

Operator action: none. Upgrade mgmt first, as always. A host from before
this release keeps its copies and ignores the purge until it is upgraded;
it doesn't hold up a deploy.

#### fix-custody-rotate-971

`tw custody rotate` re-seals every file custody entry (Worker secrets,
store and queue data keys, volume keys, object and warm keys, the OBO root
keys, the shared ID secret) under a new custody key and retires the old
one (issue #971). A copy of the state directory then stops decrypting what
is sealed from that point on; the values themselves don't change, so
secrets the copy could have read still have to be changed by hand
(`docs/secrets.md` "Rotating the custody key" says when to run it and
what else to do). It runs with tailworks stopped, like `tw custody
migrate`, maps every entry to its name the same way (an entry no name maps
to is refused before anything is written), reads every entry back under
the new key before the old one goes, and finishes an interrupted run when
run again. The rotation is a `custody_rotate` record on the mgmt audit
chain (a new `AuditKind` value; counts only), and `tw custody rotate
--json` is in `schema/cli.schema.json`. On setec custody there is nothing
here to rotate: the command says so and exits 0.

`tw doctor` has a new `custody_key` check: the file custody key's age (the
time since `custody.key` was written: the install, or the last rotation),
warning past 365 days; it fails on a key tw-mgmt would refuse and on a
rotation left unfinished, which tw-mgmt now also refuses to start on.

Operator action: none for the upgrade. If you treated tw-mgmt's state
directory as exposed after the release-artifact fix (#959), the remedy
that release note said did not exist yet is now `tw down`,
`tw custody rotate`, `tw up`, then delete the backups from before (they
hold the old key).

#### fix-upgrade-fence-warning

`tw upgrade` warns before it stops tailworks when stateful workloads would
pause (issue #909). Hosts added with `tw host add` can't heartbeat while
mgmt restarts, and after 30 s without one they stop every workload with
Durable Objects (or Workflows) in a class not marked `"fence": "never"`,
until mgmt answers again. `tw upgrade` now counts those workloads and
prints one line on stderr, `warning: 2 stateful workloads pause if mgmt is
down longer than 30 s (fence); see docs/upgrading.md`; `tw upgrade --plan`
lists it among the plan's warnings. For that, `GET /v1/deployments` items
and `GET /v1/deployments/{id}` carry `fence`, the boolean mgmt already
sends hosts in each assignment.

`tw image public ls` no longer panics on a digest shorter than 19
characters (a malformed record, or a future digest format): it prints such
a digest whole and shortens only longer ones (issue #984).

Operator action: none.

#### forget-removes-policy-850

`tw undeploy <workload> --forget` now also removes the tailnet policy
entries `tw policy --apply` / `tw deploy --apply-policy` wrote for the
workload, when no other workload's latest deployment on the tailnet needs
them (issue #850): its `tagOwners` keys, its `tailnet.connects` grants,
the caller grant, its Service's `autoApprovers.services` entry, and the
funnel `nodeAttrs` once no public workload is left. Only entries a
`policy_apply` audit record shows tailworks wrote are candidates, so the
operator's own entries are never touched; an entry the operator edited
since, a key the operator added an owner to, and a tag the rest of the
policy still uses all stay. The write is checked to remove exactly those
entries and change nothing else, validated, and written with If-Match;
it's audited `policy_remove`. This is the one policy write that isn't
additive (RT-06; security/LEDGER.md C12).

Only an admin's forget writes the policy (as only an admin may run
`tw policy --apply`); a tenant deployer's forget lists the entries in
`policyNotRemoved` instead. So does a forget whose credential lacks
Policy File write, or that hits a conflict: the forget itself still
succeeds. `--keep-policy` (`keepPolicy=true`) leaves the policy alone.

Operator action: none. With audit retention on (`-audit-max-age`,
`-audit-max-records`), entries whose `policy_apply` record was pruned are
no longer known to be tailworks' and stay.

#### host-ls-836-837

`tw host ls` replaces the LIVE column, which counted ready objects and read
as a contradiction next to a STATUS of `live`, with WORKLOADS: the host's
active deployments (`active`, `starting` or `crashloop`). hostd reports the
count in its heartbeat; mgmt counts the reported deployments for an older
hostd. The ready-object count stays available as `liveNodes` in `--json`
and in `tw status`'s capacity line. `tw status` on a linked machine prints
each host's workloads next to its live nodes.

The host embedded in the mgmt process (single-process `tw up`) now shows
`(embedded in mgmt)` in the NODE column instead of a blank cell, and the
hosts API and `tw host ls --json` mark it with `"embedded": true`. Its
`nodeID` and `dnsName` stay empty: it has no node of its own.

#### improve-mgmt-ui-ux-navigation

The admin UI has a sidebar that groups its areas (Overview; Workloads:
Deployments, Objects; Infrastructure: Hosts, Tenants; Governance:
Approvals, Audit log) and keeps the current area marked on detail and logs
pages. Deployments, hosts and tenants have their own list pages
(`/ui/deployments`, `/ui/hosts`, `/ui/tenants`). Detail pages have
breadcrumbs and put Logs and Open at the right of the title. Buttons and
links are easier to tell apart: buttons are bordered or filled, links are
in the accent colour, and links to a node's address carry a ↗.

#### node-cron-973

Node runtime: cron triggers (issue #973). A `"runtime": "node"` app declares
Vercel-style path crons in `tailworks.jsonc` `node.crons`
(`[{"path": "/api/cron", "schedule": "0 3 * * *"}]`). On each schedule the
host sends `GET <path>` to the app, with the same delivery rules as
`scheduled()` triggers: only the active host with a fresh heartbeat, at
most once a minute, no overlap, a 15-minute limit. The request carries a
signed cron header; `getCron(req)` in `@tailworks/node` verifies it and
returns `{schedule, path, scheduledTime}`, and `requireCaller` refuses it.
A 2xx answer is `ok`; any other status is logged as `exception`.
`tw dev --test-scheduled` runs one on demand. A Node bundle with
`wrangler.jsonc` `triggers.crons` is still rejected, now with a pointer to
`node.crons`.

#### otel-lgtm-stack

`deploy/observability/` is a tailnet-only OpenTelemetry backend for
tailworks: a Tailscale node (`tag:otel`) plus Grafana's otel-lgtm image
(OpenTelemetry Collector, Prometheus, Loki, Tempo, Grafana) in one
`docker compose up`. It receives `tw telemetry set --otlp http://otel:4318`,
scrapes every host's and mgmt's `/metrics`, and ships two dashboards
(tailworks · Workloads, tailworks · Platform) and alert rules on the
platform metrics. `deploy/observability/sandbox.sh up` runs it all against
a throwaway Headscale tailnet with a demo workload.

Fix: `tw_do_wakeups_total` now counts plain Durable Object classes. It only
counted facet (Host) objects, so most apps showed no wakeups.

#### patched-workerd-696

Replicated Durable Object storage (`--do-bucket`) runs on a patched workerd,
which releases now ship as `bin/workerd-cluster`, next to `bin/workerd`
(ADR-070). It is the pinned workerd with two opt-in cluster-mode
changes, built by the fork
https://github.com/rosskukulinski/tailworks-workerd, and only replicated
workloads run it:

- A bucket outage stops only a workload's Durable Objects. Its stateless
  Worker keeps serving; `tw status` shows `bucket_unreachable`, and hostd
  restarts workerd once the bucket answers (#696).
- After a workerd crash, its objects answer at once instead of about 20
  seconds later: each instance keeps its cluster node id across restarts
  (#697).

On a host without the patched binary, such as a build from source with the
npm workerd, replicated workloads behave as before. Python Workers keep the
stock workerd.

### Fixes

#### bump-workerd-20261217

The pinned workerd moves from 1.20261208.1 to 1.20261217.1, which carries
V8 16.0.141.12 (Chrome 160).

Workerd changes apps may notice:

- Durable Object alarms: `sync()` waits for an alarm that was moved later to be
  scheduled, and an abandoned alarm waits for pending commits.
- Hibernatable WebSockets drain their queued sends and closes after
  hibernating. A clean closing handshake no longer reports a spurious error.
- A JS RPC method that throws no longer triggers a spurious hang abort.
- `node:*` compatibility fixes, including `crypto.randomUUIDv7()`,
  `stream/consumers` `bytes()`, and a `URLPattern` export from `node:url`.

`enable_abortsignal_rpc` is no longer experimental, and becomes the default
on compatibility dates from 2027-01-12. `import_defer` and `udp_egress` are
new experimental flags. tailworks refuses them like the other experimental
flags, so a Worker still can't send UDP. The Pyodide bundles are unchanged.
Apps don't need changes.

`workerd --version` now prints the V8 version on a second line. `tw doctor`
shows both on one line.

Operator action: workerd moves to 1.20261217.1.

#### deps-tailscale-tags-917

Tailworks nodes are built from a released Tailscale client again: `go.mod`
pins `tailscale.com` to the v1.106.5 tag instead of `v1.107.0-pre`, a
snapshot of Tailscale's main branch (issue #917). The 1.106 release branch
was cut two commits before that snapshot, so the move trades two unreleased
main commits for the release line's fixes. From now on the pin follows
tagged releases only; each bump is its own PR, gated by the stock-client
check (`make e2e-mixed-client`) and the Headscale suite; and the stock
Tailscale client the Headscale tests and the demo run stays on the pin's
minor. The policy is in `docs/RELEASING.md`, "The tailscale.com dependency".

#### docs-adr-amendments

`tw deploy` warns when a D1 migration uses SQL that SQLite evaluates at run
time (`DEFAULT CURRENT_TIMESTAMP`, `random()`, `datetime('now')`, …) and the
database stays in mgmt's journal because the workload's host has no DO
bucket: a host that rebuilds such a database from the journal evaluates
that SQL again, so a timestamp or a random key differs from the one whose
write was acknowledged (ADR-038 as amended, ADR-060 Q.15, issue #915). The
warning names the database, the migration and the construct; `docs/d1.md`
says what to do (bind the value from JS). With a DO bucket nothing is
said: the database is in replicated DO storage and is restored, not
replayed.

`tw backup --help` says the backup covers this machine; other hosts take
their own (`docs/INSTALL.md` "Several hosts", issue #905).

#### fix-assets-html-redirect-1008

Static assets: the `html_handling` redirects (`.html` stripped, a trailing
slash added or dropped, `index.html` collapsed) now keep the path
percent-encoded, as Cloudflare's asset worker does (issue #1008). Before,
the `Location` carried the decoded file name, so a file whose name holds
`%`, `?`, `#` or a non-ASCII character redirected to a URL that did not
come back to it (`/100%25.html` went to `/100%`, `/q%3F.html` to `/q?`).
Now `/100%25.html` redirects to `/100%25` and `/%E6%97%A5/index.html` to
`/%E6%97%A5/`, with the request's query kept. `_redirects` destinations
are unchanged.

#### fix-bundle-gzip-1006

A deployment bundle is a plain tar everywhere now (issue #1006). The API
described it as "tar, optionally gzipped", and tw-mgmt did read a gzipped
one, but no host could unpack it, so a gzipped upload was accepted and
then failed on every host. tw-mgmt now refuses a gzipped bundle at deploy
and dry run with `400 bad_bundle` and a message that names gzip, and the
API spec says a plain tar. `tw deploy` has always uploaded a plain tar, so
nothing changes for it; only a client that gzipped bundles itself, which
never produced a working deployment, has to stop.

Operator action: none.

#### fix-cron-move-rerun-1130

A planned move (`tw deploy --replace`, `tw host drain`) no longer runs a
cron trigger's minute a second time on the new host when the old host ran
it a moment before the move (issue #1130). The new host used to learn the
old host's last minute only from its heartbeat, every 3 s. Now mgmt asks
the old host for it just before it moves the lease (a new push,
`POST /v1/push/cron-handover`), and the old host stops the workload's
triggers from then on. Only workloads with cron triggers pay the extra
round trip; an old host that doesn't answer within 2 s leaves the move as
it was. An unplanned takeover (the old host died or was cut off) stays at
least once for a minute run within a heartbeat of the failure
(`docs/cron-triggers.md` "Delivery").

Operator action: none. A host from before this release answers the push
with 404, and mgmt moves the workload as before.

#### fix-errorcode-drift-1088

The `/v1` contract (`api/openapi.yaml`) now lists every error code mgmt
answers (issue #1088). `ErrorCode` gains `no_rollback_target` and
`bundle_pruned`, the two refusals of `POST …/rollbacks` (`tw rollback`), and
its description table gains rows for five codes its enum already listed.
`POST /v1/objects` documents the `410 delegation_invalid` it answers for a
spawn whose parent is no longer live (`Tw-Error: delegation_invalid`, no
`tombstone`) beside `410 killed`. `docs/errors.md` has entries for the ten
mgmt codes that had none, so their `doc_url` led nowhere:
`audit_key_required`, `audit_object_foreign`, `bad_host_sig`,
`container_quota_exceeded`, `public_ingress_not_allowed`,
`registry_unavailable`, `service_api_failed`, `tier_unavailable`,
`too_many_secrets` and `unknown_secret`; its `service_conflict` entry now
covers mgmt's meaning (a Tailscale Service name that is taken) too. mgmt
answers exactly what it answered before.

Operator action: none. A client generated from the spec that switches on
`ErrorCode` can now name the two rollback codes.

#### fix-flakes-1131-1123-1054-1091

A public node no longer reports "public listener: listener already open"
while it is serving. When the node became ready, netd and hostd could both
open its Funnel listener at once; the second open failed, and the node
could keep that error (or hostd logged "public listener still not open").
Opening is now serialized, so the node listens once.

#### fix-hostd-panic-isolation-896

A bug in one tenant's goroutine no longer takes the whole host down. A Go
panic anywhere in tw-hostd used to end the process, and with it every
tenant's nodes and workloads on that host (and mgmt, in single mode),
until the service manager restarted it (issue #896). hostd now recovers
panics at the goroutine roots that serve one tenant and hold no shared
state: a tenant's ingress requests, an instance's host API and egress
proxies, egress TCP tunnels, container exec streams, an instance's
process supervisors, a workload's telemetry exports, cron and queue runs
and path probes. Only that goroutine ends; the request, if one was being
served, gets `500 internal`. Each recovered panic is one `ERROR` line in
the host's log with the tenant, workload, role and stack, and one count
in the new `tw.host.panics` metric (`tw_host_panics_total`, by
`tw.tenant.id`, `tw.workload`, `tw.role`). A panic in a goroutine that
owns shared host state (the heartbeat and assignment loops, object and
workload state changes, the tenant registries) still exits the process on
purpose: a half-updated state would be worse than the restart.

#### fix-joined-backup-1063

`tw backup` and `tw restore` work on a host joined with `tw up --join`
(issue #1063). There is no control plane on such a host, but `tw backup`
used to describe one: its `backup.json` said `"store": "sqlite"` with every
migration pending, an empty `mgmt/mgmt.db` was created in the backup, and
the output told you it held the custody key. `tw restore` of that backup
then copied the empty store into the state dir and failed at the restore
fence (`restore_failed`: no such table `leases`). Now the backup holds the
host's Durable Object storage, fs R2 bytes and `tw.json`, with `"store":
"none"` and `"custody": "none"` in `backup.json` (new values in the `tw
backup --json` and `tw restore --json` output), and `tw restore` of it on
that host puts `hostd/` back, keeps what it replaced in
`backups/<time>-before-restore`, leaves `tw.json` and the node state alone
and runs no fence. A backup an older tw took on a joined host (the one
that says `"sqlite"`) restores the same way there: `tw restore` goes by its
`tw.json`. `tw restore` refuses a control-plane backup on a joined host,
and a joined host's backup, old or new, on the mgmt machine
(`bad_request`), where it used to replace the store with the empty one;
`tw backup --hostd=false` is refused on a joined host. `mgmt.CheckSchema`
(`tw-mgmt migrate --check`) reports a missing SQLite store instead of
creating an empty one.

#### fix-joined-upgrade-1098

`tw upgrade` on a host joined with `tw up --join` no longer treats it as a
control plane (issue #1098). Its `--plan` listed a backup of the state
dir's `mgmt/` (store + custody), a store restore and the release's
contract migrations; its backup held an empty `mgmt/`; and when the new
release failed its health check, the automatic rollback restored and
fenced the empty `mgmt/mgmt.db` an older `tw restore` could leave on such
a host (#1063), failed with `no such table: leases` and left tailworks
stopped. Now the plan, the backup and the rollback there are `tw.json`'s
alone: no store is read, copied, restored or fenced, and the hints after a
failed upgrade or rollback name `tw logs --component hostd` instead of
mgmt's log. `tw upgrade rollback` with another joined host's backup is
refused (`bad_request`) before anything changes, since that backup's
`tw.json` would make this machine the other host; `--restore` skips such a
backup. When `tw upgrade rollback` fails on a joined host after it kept
the state it replaces, its fix says how to put that back: copy the kept
`tw.json` back, after `tw restore` of the kept directory when it holds the
host's Durable Object storage and R2 bytes (it used to say `tw restore`
alone, which leaves `tw.json` as it is there and refuses a `tw.json`-only
backup). `tw custody migrate` refuses on a joined host (`joined_host`,
naming the command to run on the mgmt machine): it used to open, so
create, a store and a custody key in the state dir's `mgmt/`, even with
`--dry-run`. `tw custody rotate`'s refusal there now names the mgmt
machine too. The supervisor no longer creates an empty `mgmt/` in a
joined host's state dir.

#### fix-jsonc-hujson-922

Hosts read `wrangler.jsonc` and `tailworks.jsonc` with the same JSONC parser
as `tw` and mgmt (hujson), so a config means one thing everywhere (issue
##922). Parsing is slightly stricter than before: a leading comma (`[,]`,
`{,}`) and a `//` comment on the last line without a newline after it,
which hosts used to accept silently, are refused, and the error names the
file, line and column (`wrangler.jsonc: hujson: line 4, column 1: parsing
comment: unexpected EOF (a // comment on the last line needs a newline
after it)`). `tw deploy` already refused such a config at mgmt, so no
deployed app changes. A config file over 1 MiB, or with more than 100000
`[` and `{` characters, is refused before it is parsed.

#### fix-kv-journal-500-1046

A KV namespace can no longer be broken through the store journal API
(issue #1046). `POST .../stores/kv/{name}/journal` (and the `append`
phase of a journal rebuild) used to accept any bytes as an entry, and
every later read of that namespace (`tw kv key get`, the KV admin API)
answered `500 internal` because the entry is not a KV entry. mgmt now
decodes each entry of a `kv` append first and refuses the whole batch
with `400 bad_request` naming the first bad entry (`entries[2]: kvwire:
…`); nothing is appended. Workers' own KV writes and `tw kv key put` already
write KV entries and are unaffected; `r2` and `d1` stores are unchanged.

#### fix-kvwire-fold-998

A KV namespace's listing no longer depends on every journal entry being a
KV entry a reader can name (issue #998). An entry whose key or metadata
KV's rules refuse (an empty key, `.`, `..`, a key over 512 bytes, metadata
that is not JSON), which only a writer bypassing the KV module could have
appended, used to be listed by `tw kv key ls` and the KV admin API as a key
that `get` and `delete` then refused, and metadata that is not JSON failed
the whole listing. Such entries are now left out and counted: `tw kv key
ls` ends with `n unreadable entries left out`, and `GET
…/stores/kv/{name}/keys` and `tw kv key ls --json` have `unreadable`
(absent when there are none). hostd refuses such an entry at its host API
(`POST /v1/store/append`, kind `kv`) with `400 bad_request` naming the
entry, and mgmt's journal API refuses it the same way (it has refused
entries that are not KV entries at all since issue #1046).

#### fix-mint-landed-1053

A mint whose commit timed out against a slow store no longer loses its
credential (issue #1053). When the commit of a new object's auth key
returned an error, mgmt re-read the object to tell a commit that had
landed from one that had not. If that read failed too, it treated the
outcome as "did not land" and deleted the key and the custody entry of
an object the commit had in fact minted: the object stayed `minted`,
every credential release answered `custody: not found`, and it never
became ready. The outcome is now three-valued. The read is retried
within the mint's budget, and an outcome still unknown is settled later
on a fresh context: the attempt is kept when the object holds its key
and undone otherwise, bounded to about two minutes before mgmt gives up
and logs the IDs at error (the key expires at the API within 5 minutes).
The unknown case is logged at warn (`mint outcome unknown; reconciling`)
and counted in `tw.platform.mint.unknown` by how it settled (`kept`,
`undone`, `unresolved`). The pooled-key adoption path had the same flaw
and gets the same fix.

#### fix-nightly-2026-12-14

The `AuditKind` enum in `api/openapi.yaml` now lists `promote`, the kind mgmt
has recorded for `tw promote` since ADR-048. With mgmt enforcing the spec on
every request, `GET /v1/audit?kind=promote` would otherwise be refused
`400 bad_request`.

#### fix-oci-parseref-host-999

An image reference whose registry is not a valid host (for example
`ghcr.io#evil/x`, `a b.c/x`, `.com/x` or `a_b-c.d/x`) is now refused with
`image reference "...": bad registry host "..."` instead of being parsed
and dialled. Registry hosts follow Docker's reference grammar: a DNS name,
an IPv4 address or a bracketed IPv6 literal, with an optional port.

#### fix-preflight-config-1089

A deploy request that names its `namespaces` and whose bundle has a
`tailworks.jsonc` that can't be read is now refused with `400 bad_bundle`
naming the file by both the dry run (`POST /v1/deployments?dryRun=true`)
and the deploy, as it already was without `namespaces` (issue #1089).
Before, the dry run answered 200 for it. The deploy refused a syntax error,
but went ahead without the whole file when a field only mgmt reads had the
wrong type (for example `"replicas": "two"`), so the file's Service, public
routes, replicas, placement and spawn limits were ignored. A bundle with no
`tailworks.jsonc` still deploys when the request names its `namespaces`.
`tw` never sends `namespaces`, so only direct API clients see a change.

#### fix-public-https-required-1119

A deploy of an app with tailworks.jsonc `"public"` routes now fails with
`https_required` when the tailnet issues no HTTPS certificates: HTTPS
Certificates or MagicDNS is off (issue #1119, ADR-029 D6 step 3). Before,
the deploy went through, but Funnel serves HTTPS only, so its routes never
answered. The refusal comes before the new deployment replaces the active
one, which keeps serving, and `tw deploy` shows it as the detail of
`deploy_failed`. To fix it, turn on MagicDNS and HTTPS Certificates in the
admin console (DNS page) and deploy again. A public deploy now also waits
for its workload's tailnet node to join before it goes live, as a
`tailnet.https` deploy already does.

Operator action: none. A public app whose routes never answered because
the tailnet had no HTTPS certificates gets `https_required` on its next
deploy.

#### fix-public-refused-1143

Public routes: a deployment that hasn't gone active, or that failed or was
refused, no longer changes the public ingress of the deployment that is
serving (issue #1143). hostd reconciled a workload's public node from the
assigned deployment on every assignment sync, whether or not that
deployment was the one serving. A sync that ran while a deployment with
public routes was still starting could start a public node for it, even if
the deploy was then refused (`https_required`) and the older deployment,
without public routes, kept serving. And a failed deployment without public
routes closed the serving deployment's public listener. Now only the
deployment a host is serving applies its public routes; a new deployment
applies them when it goes active, as before.

#### fix-queue-fill-lease-1141

Queues: a push consumer no longer gets the same message twice in one
batch (issue #1141). hostd now extends a batch's leases from the moment
its first message is claimed, through the batch fill and the `queue()`
run. Before, nothing extended them until `queue()` started. If filling
the batch took longer than the visibility timeout (a slow claim on a
loaded host), a fill claim could take the batch's first message again.
That counted an extra attempt, which with a low `max_retries` could send
the message to the dead-letter queue early.

#### fix-rollback-joined-1086

`tw upgrade rollback --restore` (or with a backup dir) works on a host
joined with `tw up --join` (issue #1086). It used to take the host's
`tw upgrade` backup for a Postgres install's: it created an empty `mgmt/`
in the state dir, printed `pg_restore` and `tw-mgmt restore-fence` steps
that don't apply to a host with no control plane, and left tailworks
stopped. Now it puts back what the host's backup holds, `tw.json` and,
from a `tw backup` taken there, the host's Durable Object storage and R2
bytes, runs no restore fence, starts the host again and reports
`"store": "none"` (a new value in the `tw upgrade rollback --json`
output). It keeps the `tw.json` it replaces in
`backups/<time>-before-rollback` first, and creates no `mgmt/` there.
Without `--restore` only the binaries go back, as before. A joined host's
backup is refused on a machine that isn't a joined host, and a control
plane's backup on a joined host (`bad_request`), before anything changes;
so is a backup whose `backup.json` this tw can't read, on any machine
(it used to be found out after tailworks had stopped).

#### fix-supply-chain-scripts

Release supply chain, from the December 2026 audit (#885, #888, #889, #890).

- **`install.sh` refuses a signed release it can't check.** Without
  `ssh-keygen` (OpenSSH) it used to warn and install; now it stops with the
  same message as `get.sh`, and `--allow-unsigned` installs anyway. `tw
  upgrade` and a host's self-upgrade verify the signature in Go before they
  run `install.sh`, so on a machine without `ssh-keygen` they pass it
  `--allow-unsigned` themselves and keep working.
- **Build provenance.** Every release tarball and the release's
  `SHA256SUMS` carry a GitHub build provenance attestation next to the SSH
  signature: `gh attestation verify SHA256SUMS -R rosskukulinski/tailworks`
  (INSTALL.md, "Verify a release"). The arm64 sandbox rebuilds published to
  ghcr.io get one too.
- The e2e container image's base images are pinned by digest and watched by
  Dependabot; `scripts/check-secrets.sh` also flags private keys and GitHub,
  AWS, npm and Slack tokens.

Operator action: a machine that installs release tarballs by hand with
`install.sh` needs OpenSSH's `ssh-keygen` (it already did for `get.sh`), or
`--allow-unsigned`.

#### fix-test-flakes-1079-1080

`tw dev --inspector-port 0` now serves the debugger on a free loopback
port, as `--port 0` and `--console-port 0` already do, and prints the port
it picked (with `--json`, the `inspector` event's `addr` has it). Before,
0 turned the inspector off, the same as leaving the flag out. Without the
flag there is still no inspector.

#### fix-workload-name-1129

A workload name that the host can't run is now refused up front (issue
##1129). `tw deploy`, `tw dev`, `tw policy`, and the commands that take the
workload from the app in the current directory (`tw d1`, `kv`, `r2`,
`secret`, `store`) check the name before building or uploading anything.
The error says where the name came from (for example wrangler.jsonc
`"name"`), states the rule (lowercase letters, digits and `-`, starting
with a letter or digit, at most 41 characters), and shows how to fix it:
rename it, or pass `--name` / `--workload`. Before, an app named
`MyWorker` got a bare "not a DNS label" error.

The mgmt API now uses the host's rule too. The workload patterns in
`api/openapi.yaml` (`DeploymentCreate.workload`, the `workload` path
parameter, a queue call's `workload` query parameter, public names and the
workload part of a volume ID) go from 63 characters to 41. The deploy
handler checks the same rule as well, and so does the check on preview
and replica names. A name of 42 to 63 characters already failed on the
host, so nothing that deploys today stops working. It now gets
`400 bad_request` from mgmt instead of a failed deployment.

Operator action: none.

#### fuzz-config-readers

`tw audit` and the console's audit page no longer show `%!s(<nil>)` for a
`create` record whose `namespace` or `name` is missing or not a string;
the field prints as it is.

A wrangler `services` binding name is capped at 128 characters at deploy,
the length the API that resolves a binding already requires; a longer name
was accepted and could never be called.

`tw d1 migrations apply` no longer sends an empty statement to D1 for a
chunk of a migration file that holds only comments and a form feed or
another non-ASCII space between them; such a chunk is dropped like one
with ordinary whitespace.

#### fuzz-wire-formats

`tw kv put` and the KV admin API now refuse metadata that is not UTF-8
("metadata must be UTF-8"). Before, metadata that was valid JSON but held
invalid bytes was accepted and stored with those bytes replaced by U+FFFD,
so what was stored was not what was checked. JSON written by Worker code
is always UTF-8, so nothing a Worker writes changes.

A node certificate (the per-object certificate mgmt signs at `ready`) now
has exactly one wire form: a text that decodes to the same bytes only
because of non-zero base64 padding bits or ignored line breaks is refused
as malformed. Every certificate mgmt has issued is unchanged and still
verifies.

#### fz-assetrules-926

`_redirects` and `_headers` files are now refused when a path, destination
or header value holds a control character (below 0x20, or 0x7f; a tab
between fields is still fine) or invalid UTF-8. The error names the line,
for example `_headers:3: "/\xc4": invalid UTF-8`. Before, such a rule was
accepted and then failed at request time: the router's Headers API refuses
a control character (so the rule's path returned a 500), and invalid UTF-8
turned into U+FFFD, so the rule matched a different path than the file
named (issue #926).

#### no-cert-code-1039

`tw_platform_api_errors_total` no longer counts the hosts' certificate
lookups of callers that aren't tailworks objects, such as a person's
device or a CI runner (issue #1039). Each such caller used to add one
`404 not_found` per host every 2 s, so the lookups were the top "API
error" on a healthy tailnet and hid real `not_found`s. mgmt now answers
that lookup with its own code, `404 no_cert` (`docs/errors.md`), which
the metric skips. The platform dashboard's "API errors / s by code"
panel says so.

Operator action: none. The answer is still a 404, so a host from before
this release reads `no_cert` as "not an object", as it read `not_found`.
A new host against an older mgmt gets `not_found` and reads it the same
way. Until mgmt is upgraded, the metric still counts those lookups as
`not_found`. If an alert or dashboard of yours filters out
`tw_error_code="not_found"` to hide them, it can stop doing that.

## v0.8.0 (2026-12-12)

workerd 1.20261208.1.

### Features

#### undeploy-forget

`tw undeploy <workload> --forget` removes a workload you're done with
(issue #840). It undeploys the workload if it still runs, asks first
(`--yes` skips the prompt, and is required without a terminal), then
deletes its deployment history and its killed and failed objects, releases
every name it had, and has every host that ran it delete its Durable
Object storage (`tenants/<tenant>/workloads/<workload>/`, and its
replicated DO storage in the bucket with `-do-bucket`). A host that is
offline does it when it comes back. Its data goes too: its D1, KV and R2
stores (journals, data keys and R2 blobs), the queues it declared that no
other workload declares (with their messages), its secrets and its DO
volume key. A replica group's stores are the base workload's, so
forgetting a replica (`<w>--r<n>`) keeps them. Only the audit log stays,
with a `store_delete`, `queue_delete` and `secret_delete` record for each.
The API is `DELETE /v1/tenants/{id}/workloads/{workload}`
(`409 workload_running` while it, or a replica or preview of it, runs),
audited `workload_forget`. A deploy of a just-forgotten
name waits until the live hosts have deleted the old storage
(`409 workload_purging` after 20 s).

Operator action: none. Upgrade mgmt first, as always. A host from before
this release ignores the purge until it is upgraded; it doesn't hold up a
new deploy of the name.

### Fixes

#### fix-doctor-npm-vm-hint

`tw doctor`'s fix for a missing or mismatched npm microVM guest package now
prints one shell line (`npm install -g @tailworks/vm-<platform>@<version> &&
tw down && tw up`). It used to print `… then tw down && tw up`; pasting
that made npm also install the unrelated `tw` package from the registry,
which failed with `EEXIST` on the `tw` binary.

#### fix-launchd-up-after-down

On macOS, `tw up` after `tw down` failed with `service_failed`
(`launchctl bootstrap … failed: Bootstrap failed: 5: Input/output error`).
`tw down` stops the login service but leaves it loaded, and `tw up` tried
to load it again. `tw up` now starts the loaded service instead.

#### fix-twupgrade-health-flake

`tw upgrade` on a `tw up` machine now flushes the installed release and the
backup to disk (and drops the extracted release) before it starts the new
release. On a slow disk the new tw-mgmt's first store writes used to wait
behind that writeback, so mgmt didn't answer during the health check and the
upgrade was rolled back with only a timeout as the reason. A failed health
check now also reports what mgmt last said (for example that it runs the
wrong version) when a later check got no answer.

#### status-hide-unassigned

`tw status` no longer lists an undeployed workload as failed
(`✗ … stopped · lease revoked`) until the host agent restarts. Workloads the
host stopped because they are no longer assigned to it (undeployed, or moved
to another host) are left out of the text output and of `workloads` in
`tw status --json`. A workload that is stopped but still assigned, such as
one fenced after the host lost contact with mgmt, is still listed.

#### ui-hide-stopped

The mgmt console (`/ui/`) now lists what `tw ls` lists: the overview, tenant
and objects pages hide stopped (undeployed) deployments and objects that are
no longer live, and say how many they hid. "Show stopped and killed" (`?all=1`)
lists them all. On the objects page an explicit status filter still wins, so
`status=killed` lists the killed objects. A deployment's or object's own page
is unchanged.

## v0.7.0 (2026-12-12)

workerd 1.20261208.1.

### Breaking

#### daemon-flags-489

`tw-hostd` and `tw-mgmt` now run with the timing `tw up` has always used,
so hosts added with `tw host add` and mgmt replicas run the tested values:
the host heartbeat is 1 s (was 3 s), a killed node answers object_killed
for 12 s (was 10 s), and `tw-mgmt` deletes a killed object's device 8 s
after the kill (was at once). A kill through a `tw-mgmt` you run yourself
now returns the devices still to be deleted in `devicesDeleting`, and each
host sends three times as many heartbeats (well within the default
per-host API limit). `tw up` is unchanged.

Removed daemon flags that nothing set: `tw-hostd -vm-kernel`, `-vm-rootfs`,
`-vm-helper`, `-firecracker`, `-jailer`, `-vz-vmm`,
`-vm-container-kernel`, `-container-image-cache` and `-install-prefix`,
and `tw-mgmt -version`. For one release they are still accepted, hidden
from `-help` and ignored with a warning; `tw up` no longer passes
`-version`. The microVM paths take their defaults (the release's guest
assets, the tw-vmhelper socket, `/usr/local/bin/firecracker` and `jailer`),
or the environment variables `TW_VM_KERNEL`, `TW_VM_ROOTFS`,
`TW_VM_HELPER`, `TW_VM_CONTAINER_KERNEL`, `TW_VZ_VMM`, `TW_VM_FIRECRACKER`
and `TW_VM_JAILER` in `tw-hostd`'s environment. `-self-upgrade` upgrades
the install.sh prefix `tw-hostd` runs from.

`tw-hostd -help` and `tw-mgmt -help` list their flags in sections
(Identity and topology, Timing, Security, …, Development and test). A
missing control URL now names the value to pass.

Operator action: remove the flags above from service units before the
next release. To keep the old timing, pass `tw-hostd -heartbeat 3s
-kill-tombstone 10s` and `tw-mgmt -device-delete-delay 0`.

#### rm-object-cert-route-520

`GET /v1/objects/{id}/certificate` is removed. It was deprecated in 0.6.0 and
returned the same node certificate as
`GET /v1/certificates/{stableNodeID}?tenant=`, the route hostd and the admin
UI use. It now answers 404, and the `not_ready` error code, which only this
route sent, is gone. This removal skips ADR-041's two-release wait, by
maintainer decision (#520).

Operator action: scripts that still call `GET /v1/objects/{id}/certificate`
must read the object's `stableNodeID` and `tenantID` (`GET /v1/objects/{id}`)
and call `GET /v1/certificates/{stableNodeID}?tenant=<tenantID>` instead.

### Upgrade actions

#### approve-lists-533

`tw approve` now lists too: with no instance (`tw approve`,
`tw approve <workload>`) it shows the Workflow approvals waiting for a
decision, and `--decided` adds the decided and timed-out ones. With
`<workload> <instance>` it decides, as before. `tw approvals` still works
as a hidden alias that only lists (and still takes `--all`); given a
second positional it is refused with `bad_request`, so it can never
decide. `--reject`, `--comment`, `--workflow` or `--step` without
`<workload> <instance>`, and `--decided` with one, are `bad_request`.
The list's `--json` schema is now `$defs/approve.list` (was
`$defs/approvals`); the document itself is unchanged. The `openapi.yaml`
change is description text only.

#### daemon-flags-489

`tw-hostd` and `tw-mgmt` now run with the timing `tw up` has always used,
so hosts added with `tw host add` and mgmt replicas run the tested values:
the host heartbeat is 1 s (was 3 s), a killed node answers object_killed
for 12 s (was 10 s), and `tw-mgmt` deletes a killed object's device 8 s
after the kill (was at once). A kill through a `tw-mgmt` you run yourself
now returns the devices still to be deleted in `devicesDeleting`, and each
host sends three times as many heartbeats (well within the default
per-host API limit). `tw up` is unchanged.

Removed daemon flags that nothing set: `tw-hostd -vm-kernel`, `-vm-rootfs`,
`-vm-helper`, `-firecracker`, `-jailer`, `-vz-vmm`,
`-vm-container-kernel`, `-container-image-cache` and `-install-prefix`,
and `tw-mgmt -version`. For one release they are still accepted, hidden
from `-help` and ignored with a warning; `tw up` no longer passes
`-version`. The microVM paths take their defaults (the release's guest
assets, the tw-vmhelper socket, `/usr/local/bin/firecracker` and `jailer`),
or the environment variables `TW_VM_KERNEL`, `TW_VM_ROOTFS`,
`TW_VM_HELPER`, `TW_VM_CONTAINER_KERNEL`, `TW_VZ_VMM`, `TW_VM_FIRECRACKER`
and `TW_VM_JAILER` in `tw-hostd`'s environment. `-self-upgrade` upgrades
the install.sh prefix `tw-hostd` runs from.

`tw-hostd -help` and `tw-mgmt -help` list their flags in sections
(Identity and topology, Timing, Security, …, Development and test). A
missing control URL now names the value to pass.

Operator action: remove the flags above from service units before the
next release. To keep the old timing, pass `tw-hostd -heartbeat 3s
-kill-tombstone 10s` and `tw-mgmt -device-delete-delay 0`.

#### do-bucket-probe

Replicated Durable Object storage now checks your bucket before relying on
it. `tw up --do-bucket` checks a new or changed bucket and refuses one that
can't keep two hosts from owning the same object. That includes a bucket
that ignores `If-None-Match` or `If-Match`, lets racing conditional writes
both succeed, or answers with weak ETags. The new error codes are
`do_bucket_unsupported`, `do_bucket_denied` and `do_bucket_unreachable`.
`tw doctor` runs the same check (`do_bucket`), and `tw-hostd -do-bucket`
runs it at startup. workerd's own check sends one write at a time, so it
misses races. The host inside a single-process `tw up` runs it at startup too.
docs/do-replication.md now has a "Which buckets work" section, with setup
steps for R2, AWS S3 and Google Cloud Storage. Garage doesn't work.

Google Cloud Storage works as `--do-bucket gs://bucket/prefix`, with an
HMAC key in `--do-bucket-credentials`. Cloud Storage ignores `If-Match` and
`If-None-Match` on a PUT, so tw-hostd's bucket proxy turns them into
generation preconditions and reports generations as versions, as workerd's
own Cloud Storage client does. Given as `s3://`, Cloud Storage fails the
check.

Operator action: a host with a DO bucket (`tw-hostd -do-bucket`, or
`tw up --do-bucket`) whose bucket fails the check, or refuses its
credentials, no longer starts. Run `tw doctor` before you
upgrade.

#### fix-forkbomb-exec-hang

A container's process limit (`pids.max`) now scales with its memory: 4 per
MiB, at most 4096. Containers of 1 GiB or more keep 4096; a `lite` (256 MiB)
container now gets 1024 instead of 4096. With 4096, a fork bomb in a small
container ran its guest out of memory before it reached the limit, so the
runaway exec could hang until the caller's timeout, or the container died.
Now `timeout` and similar ends such an exec on time. Neighbours were never
affected.

#### py-dedicated-snap-768

Python Workers whose compatibility date is 2025-10-16 or later, or that
set `python_dedicated_snapshot`, now start from a dedicated Pyodide
snapshot, as on Cloudflare. The snapshot is taken after the app's top
level (its imports and globals) has run, so the top level runs once per
deployment instead of at every cold start. With the FastAPI example, a
cold start answers in about 0.4 s instead of 1.1 s on the process tier.

- **When it's made:** hostd makes the snapshot at the deployment's first
  start on each host, which adds about a second to that start. It runs the
  app's top level once in a one-off sandboxed workerd that can write only
  its work directory and has no network.
- **What the top level can do:** read `env` values and compute, as on
  Cloudflare. No I/O is allowed at the top level.
- **Where it's kept:** in the workload's own state directory, bound to the
  workload, deployment, code, vars, secrets and workerd build. It is
  checked before every start and readable only by that workload's workerd.
  A redeploy replaces it, and an undeploy removes it.
- **In a microVM:** it travels in the VM's bundle, like the baseline.
- **Fallback:** if the run fails, the deployment starts from the baseline
  and the reason is logged.

Apps that set `disable_python_dedicated_snapshot`, or are dated earlier,
keep the baseline, and so does every app under `tw dev`.

#### py-snapshots-426

Python Workers start about 0.6 s faster. hostd restores Pyodide from a
baseline memory snapshot instead of starting it from scratch, on the
process tier (including `tw dev`) and in a microVM (FastAPI example on the
process tier: first response after about 0.9 s instead of 1.5 s).

- **What it holds:** Pyodide's memory right after start-up, with none of
  the app's code or data.
- **How it's made:** hostd produces it once per workerd version and
  compatibility date/flags, under the host's sandbox, and checks its
  SHA-256 before every start.
- **Where it lives:** in `<pyodide dir>/snapshots/`, which workerd can read
  but not write.
- **In a microVM:** hostd sends the snapshot in the VM's bundle with its
  SHA-256, and guestd checks it before the guest's workerd loads it. hostd
  sends it only when the guest image's workerd is the host's build;
  otherwise the VM starts without one. A microVM host now fetches the
  pinned Pyodide bundles once (about 53 MB) to make the snapshot.

The Python worker now always runs with `disable_python_dedicated_snapshot`,
so it accepts the baseline. Apps whose compatibility date (2025-10-16 or
later) or flags select dedicated snapshots therefore run their top-level
code at every cold start, not once at deploy as on Cloudflare. Dedicated
snapshots are #768.

Operator action: install the guest image from this release; an older guest
ignores the snapshot.

#### readme-quickstart-483

The README quick start is now three steps: install, `tw up` (which
prints the one policy line to paste and the OAuth client to create), and
`tw init hello && cd hello && tw deploy`. Every next-step hint agrees with
it: `install.sh` ends with `Next: tw doctor   then   tw up`; `tw up`,
`tw link` and the `not_up` error suggest `tw init hello && cd hello && tw
deploy` and plain `tw up`; `tw init` and `npm create tailworks` print `cd
<dir> && tw deploy` (it asks before writing the policy lines, so
`--apply-policy` is no longer needed on a terminal), then `tw dev` to try
it first. The whole policy snippet for pasting by hand moved to
docs/INSTALL.md.

#### rm-object-cert-route-520

`GET /v1/objects/{id}/certificate` is removed. It was deprecated in 0.6.0 and
returned the same node certificate as
`GET /v1/certificates/{stableNodeID}?tenant=`, the route hostd and the admin
UI use. It now answers 404, and the `not_ready` error code, which only this
route sent, is gone. This removal skips ADR-041's two-release wait, by
maintainer decision (#520).

Operator action: scripts that still call `GET /v1/objects/{id}/certificate`
must read the object's `stableNodeID` and `tenantID` (`GET /v1/objects/{id}`)
and call `GET /v1/certificates/{stableNodeID}?tenant=<tenantID>` instead.

#### stable-workload-name

A workload's node is now named after the workload: `tw-<workload>` (with
the tenant's name prefix, and your `--hostname-prefix` in place of `tw-`),
instead of `tw-<workload>-<id>`. Other apps on the tailnet can call it as
`http://tw-<workload>/`, and the name stays across redeploys, `tw undeploy`
and deploy, and `tw down --purge`. Object nodes keep their ID-based names.
A workload that declares `"public"` routes keeps the old name, since its
public node already uses the workload's name for the public URL, and so
does a workload named like tailworks' own nodes (`mgmt`, `host…`).

Existing workload nodes are renamed in place at their next deploy, once
their host runs this release (hosts advertise the `workload-node-name`
feature). Anything that called a workload by its old
`tw-<workload>-<id>` name must switch to `tw-<workload>`; `tw ls` shows
the new name.

Operator action: upgrade the hosts, then redeploy a workload to move it to
its new name.

#### svc-default-750

A workload with `"replicas"` > 1 now gets the Tailscale Service
`svc:<workload>` by default when its `tailworks.jsonc` has no
`tailnet.service`: a Service is how several replicas share one name and
address. `"tailnet": { "service": false }` opts out; `true` or a name work
as before. `tw deploy` marks the Service line "(default for replicas > 1;
`tailnet.service: false` turns it off)", and when the Services scope or
the `autoApprovers.services` entry is missing, the deploy fails as it does
for an explicit Service, with `"service": false` added to the fix. On
Headscale the default doesn't apply. Single-instance workloads are
unchanged.

The `mcp` template now hosts a Service (`"service": true`), so other apps
call it at a stable `http://<app>/`; its policy comment grants the app cap
on `svc:<app>`. On a Headscale `tw`, `tw init --template mcp` leaves the
line out. The `ai-agent` template's grant stays on `tag:tw-wl-mcp`: its
service binding dials the workload node.

Operator action: existing workloads with `replicas` > 1 and no
`tailnet.service` get a Service at their next deploy. They need an OAuth
client with Services › Write and the `autoApprovers.services` entry
(`tw policy --apply` writes it), or `"tailnet": { "service": false }`.

#### svc-https-749

A workload with both `tailnet.service` and `tailnet.https` is now served on
`https://<service>.<tailnet>.ts.net/` too, with a certificate for the
Service's own name. tailworks terminates the TLS itself (not Tailscale's
serve), so the Worker still sees the real caller, and an `https://`
`request.url`. The Service definition lists `tcp:443` next to `tcp:80`
while `https` is on; `tw deploy` prints the `https://` Service URL, the
caller grant it and `tw policy` print for the `svc:` name covers both
ports, and the preflight warns about a caller whose grant to the Service
covers `tcp:80` but not `tcp:443`.

Such a workload is placed only on hosts that offer the new
`service-https` feature.

Operator action: upgrade the hosts before deploying a workload with both
settings, and add `"tcp:443"` to the `ip` of your callers' grants to the
`svc:` name.

#### tw-up-join-744

`tw up --join <file>` adds a machine as a host: run `tw host add <host-id>` where mgmt runs, install tw on the new machine, copy the join file there and run `tw up --join <host-id>.join.env`. That machine runs only the host agent (no mgmt, no OAuth client) under the same supervisor and login service as any `tw up`, and `tw status`, `tw doctor`, `tw logs --component hostd`, `tw down` and `tw upgrade` work there. `tw.json` records it as mode `joined`, so a plain `tw up` brings the same host back. `tw host add` now prints `tw up --join` as the step on the new machine; `tw-hostd -join-token-file` stays the low-level path for containers and hand-written units. `tw up --json` and `tw status --json` on a joined host carry `joinedTo` (mgmt's URL).

### Features

#### approve-lists-533

`tw approve` now lists too: with no instance (`tw approve`,
`tw approve <workload>`) it shows the Workflow approvals waiting for a
decision, and `--decided` adds the decided and timed-out ones. With
`<workload> <instance>` it decides, as before. `tw approvals` still works
as a hidden alias that only lists (and still takes `--all`); given a
second positional it is refused with `bad_request`, so it can never
decide. `--reject`, `--comment`, `--workflow` or `--step` without
`<workload> <instance>`, and `--decided` with one, are `bad_request`.
The list's `--json` schema is now `$defs/approve.list` (was
`$defs/approvals`); the document itself is unchanged. The `openapi.yaml`
change is description text only.

#### approve-warn

`tw deploy` warns when an app has Workflows but no
`github.com/rosskukulinski/tailworks/cap/approve` grant lets anyone
approve them yet, and prints a grant to paste (with `src` for you to fill
in). The deploy still succeeds. `tw policy` adds an optional approvers
section with both grants (the app's page and `tw approve`); `--apply`
never writes it. The deploy preflight reports `unapprovedWorkflows`, and
`tw policy --json` has `approverGrants`.

#### do-auto-failover-542

Workloads whose Durable Objects are replicated to a bucket now move with
their objects, and fail over by themselves. When a host stops
heartbeating, mgmt waits for the workload's lease to expire (the host has
fenced itself by then), then redeploys it on another host that uses the
same bucket. Its objects come back from the bucket with every acknowledged
write. The deploy is audited as `tw-failover`. `tw deploy --replace` and
`tw host drain` move such workloads without `--force-takeover` or
`--allow-local-state-loss`.

Each host with `-do-bucket` now advertises a fingerprint of its bucket,
prefix and endpoint (a `do-bucket:…` feature). A replicated workload is
placed only on hosts with the same one, so give every host the same
`-do-bucket` and `-do-bucket-endpoint`. Workloads that keep DO storage on
local disk keep the guarded moves of ADR-028. Until a host runs this
version, its workloads keep them too. See docs/do-replication.md, "Moves
and automatic failover".

#### do-bucket-probe

Replicated Durable Object storage now checks your bucket before relying on
it. `tw up --do-bucket` checks a new or changed bucket and refuses one that
can't keep two hosts from owning the same object. That includes a bucket
that ignores `If-None-Match` or `If-Match`, lets racing conditional writes
both succeed, or answers with weak ETags. The new error codes are
`do_bucket_unsupported`, `do_bucket_denied` and `do_bucket_unreachable`.
`tw doctor` runs the same check (`do_bucket`), and `tw-hostd -do-bucket`
runs it at startup. workerd's own check sends one write at a time, so it
misses races. The host inside a single-process `tw up` runs it at startup too.
docs/do-replication.md now has a "Which buckets work" section, with setup
steps for R2, AWS S3 and Google Cloud Storage. Garage doesn't work.

Google Cloud Storage works as `--do-bucket gs://bucket/prefix`, with an
HMAC key in `--do-bucket-credentials`. Cloud Storage ignores `If-Match` and
`If-None-Match` on a PUT, so tw-hostd's bucket proxy turns them into
generation preconditions and reports generations as versions, as workerd's
own Cloud Storage client does. Given as `s3://`, Cloud Storage fails the
check.

Operator action: a host with a DO bucket (`tw-hostd -do-bucket`, or
`tw up --do-bucket`) whose bucket fails the check, or refuses its
credentials, no longer starts. Run `tw doctor` before you
upgrade.

#### join-self-upgrade-751

A host joined with `tw up --join` takes fleet upgrade runs again, as a
hand-run `tw-hostd -self-upgrade` did before `tw up --join` existed. When
tw runs from a release tarball (install.sh prefix), the supervisor starts
the host agent with `-self-upgrade`; once an upgrade run has installed the
new release there (exit status 75), the supervisor restarts itself in
place from the new `tw`, which starts the new host agent. An npm install
doesn't upgrade itself, because npm owns its binaries: the run shows that
host as an operator step and waits until it is upgraded there with npm and
`tw up`. On the joined host, `tw status` (an `upgrades` line, and
`selfUpgrade` in `--json`) and `tw doctor`'s transport row say which
applies.

Fixed: a fleet upgrade run never got past the push to a host that upgrades
itself. mgmt read the host's answer into nothing, counted that as a failed
push, pushed the release again every few seconds while the host kept
installing it, and paused the run after `--settle`.

#### kv-admin-holder-step4

`tw kv key get`, `list`, `put` and `rm` work on a KV namespace that was
handed over to replicated Durable Object storage (ADR-060): they now go to
the namespace's Store object on the workload's host, as `tw d1` commands
do, so the workload has to be running. Journaled namespaces are read and
written through mgmt as before.

#### macos-microvm-docs-760

`tw doctor` on macOS has a `microvm_tier` row, like Linux: it names why the
microVM tier is off (an npm install without its guest package, no guest in
`share/tailworks/vm`, no `tw-vz` or one that can't configure a VM, or a
tw-hostd that started without the tier) and the one fix. The `containers`
row now gives that reason instead of only "the microVM tier is off", on
macOS and Linux. tw-hostd finds `mkfs.erofs` in `/opt/homebrew/bin` when it
isn't on PATH, so containers work under `tw up --service` on Apple silicon
with Homebrew's erofs-utils. docs/INSTALL.md has a section on the macOS
microVM tier, and docs/containers.md now says what `ctx.container.start()`
does on a host without containers: it returns, and `monitor()` and `exec()`
reject with `tier_unavailable`.

#### npm-vm-guest-759

An npm install of tailworks can now run the microVM tier and containers.
The microVM guest (the guest kernel and image, and on Linux Firecracker and
the jailer) ships as an opt-in npm package per platform,
`@tailworks/vm-darwin-arm64`, `@tailworks/vm-linux-arm64` or
`@tailworks/vm-linux-amd64`, made from the same signed release tarball and
published at the same version:
`npm install -g tailworks@<version> @tailworks/vm-<os>-<arch>@<version>`,
then `tw down && tw up`. On Linux, `tw host setup --microvm` (run with
sudo as `tw doctor` prints it) installs Firecracker and the jailer from it. tw uses the guest
only at its own version; `tw doctor` names the package to add (or the
version to install) when it is missing or stale, including in the
`containers` row, and the npm upgrade and uninstall commands include it
when it is installed.

#### py-dedicated-snap-768

Python Workers whose compatibility date is 2025-10-16 or later, or that
set `python_dedicated_snapshot`, now start from a dedicated Pyodide
snapshot, as on Cloudflare. The snapshot is taken after the app's top
level (its imports and globals) has run, so the top level runs once per
deployment instead of at every cold start. With the FastAPI example, a
cold start answers in about 0.4 s instead of 1.1 s on the process tier.

- **When it's made:** hostd makes the snapshot at the deployment's first
  start on each host, which adds about a second to that start. It runs the
  app's top level once in a one-off sandboxed workerd that can write only
  its work directory and has no network.
- **What the top level can do:** read `env` values and compute, as on
  Cloudflare. No I/O is allowed at the top level.
- **Where it's kept:** in the workload's own state directory, bound to the
  workload, deployment, code, vars, secrets and workerd build. It is
  checked before every start and readable only by that workload's workerd.
  A redeploy replaces it, and an undeploy removes it.
- **In a microVM:** it travels in the VM's bundle, like the baseline.
- **Fallback:** if the run fails, the deployment starts from the baseline
  and the reason is logged.

Apps that set `disable_python_dedicated_snapshot`, or are dated earlier,
keep the baseline, and so does every app under `tw dev`.

#### py-do-node-425

Python Durable Objects can have a tailnet node of their own. List a Python
class in `tailnet.objects` with tags and each object gets a node, reachable
at its own MagicDNS name with the verified caller. Its egress leaves as the
workload node (plain-DO mode; `"egress": "object"` and `public` are refused
for Python). Create admission applies as for JavaScript: Python code
creates, spawns and kills objects through `tailnet()` in the python
template's `tailworks.py`, and `tw kill` refuses every later call
(`killed`), deletes the object's alarm and closes its WebSockets. The Python
side of a Python Worker with such a class runs with `disable_ctx_exports`
(`enable_ctx_exports` is refused for it). See
docs/python.md#objects-with-a-node.

#### py-snapshots-426

Python Workers start about 0.6 s faster. hostd restores Pyodide from a
baseline memory snapshot instead of starting it from scratch, on the
process tier (including `tw dev`) and in a microVM (FastAPI example on the
process tier: first response after about 0.9 s instead of 1.5 s).

- **What it holds:** Pyodide's memory right after start-up, with none of
  the app's code or data.
- **How it's made:** hostd produces it once per workerd version and
  compatibility date/flags, under the host's sandbox, and checks its
  SHA-256 before every start.
- **Where it lives:** in `<pyodide dir>/snapshots/`, which workerd can read
  but not write.
- **In a microVM:** hostd sends the snapshot in the VM's bundle with its
  SHA-256, and guestd checks it before the guest's workerd loads it. hostd
  sends it only when the guest image's workerd is the host's build;
  otherwise the VM starts without one. A microVM host now fetches the
  pinned Pyodide bundles once (about 53 MB) to make the snapshot.

The Python worker now always runs with `disable_python_dedicated_snapshot`,
so it accepts the baseline. Apps whose compatibility date (2025-10-16 or
later) or flags select dedicated snapshots therefore run their top-level
code at every cold start, not once at deploy as on Cloudflare. Dedicated
snapshots are #768.

Operator action: install the guest image from this release; an older guest
ignores the snapshot.

#### py-workflows-424

Python Workflows run on tailworks (#424): a `WorkflowEntrypoint` subclass in
a Python Worker, bound under `workflows` in wrangler config, deploys with
`tw deploy` and runs under `tw dev` instead of being refused. `step.do`
(with `depends`, `concurrent` and retries), `step.sleep`, `step.sleep_until`
and `step.wait_for_event` run on the same built-in engine as JavaScript
Workflows, on both isolation tiers, and instances survive a hostd restart.
Approvals work as for JavaScript: a Python Workflow's approval wait is
listed by `tw approve` and decided only by a tailnet identity with the
approve grant, and app code can't send an approval event. Cloudflare's
python-workers-examples `workflows` example runs unmodified. See
docs/python.md#workflows.

#### r2-index-replicated-5a

R2 bucket indexes now hand over to replicated Durable Object storage too,
like KV namespaces and D1 databases (ADR-060). `tw r2 object ls` and the
`fs` backend's blob sweep ask the index on the workload's host once it has
handed over; a sweep whose question can't be answered deletes nothing.
R2 object bytes stay on the configured `-r2-backend`.

#### sandbox-digests-494

`cloudflare/sandbox` containers on arm64 hosts no longer need a manual
build and push. tailworks' arm64 rebuilds of sandbox 0.12.14, 1.0.0 and
1.0.1 are published to `ghcr.io/rosskukulinski/cloudflare-sandbox`, pinned by
digest in the default alias map, and mgmt fetches each one into its registry
on first use (verified against the digest, shared by every tenant).

Operator action: none, unless tw-mgmt runs with `-no-mirror`. Then build the
rebuilds with `guest/images/build-sandbox-images.sh` and push them with
`tw image push`, as before.

#### sdk-tailnet-mcp-536

The MCP helpers moved into the Workers SDK: import `withTailnet`,
`caller`, `requester`, `authorizeTool`, `budget`, `mcpFetch` and
`introspectionVerifier` from `@tailworks/tailnet/mcp`, and `TwBudget` from
`@tailworks/tailnet/mcp/budget-do` (issue #536). The `mcp` and `ai-agent`
templates now depend on `@tailworks/tailnet` only.

`@tailworks/mcp` is deprecated. It is now a re-export of
`@tailworks/tailnet/mcp`, kept for this release so existing apps build
unchanged, and will be retired in a later release. To migrate, change
`@tailworks/mcp` to `@tailworks/tailnet/mcp` and `@tailworks/mcp/budget-do`
to `@tailworks/tailnet/mcp/budget-do`, then drop `@tailworks/mcp` from
`package.json`. The API, the `TwBudget` class name and its Durable Object
storage are unchanged.

#### stable-workload-name

A workload's node is now named after the workload: `tw-<workload>` (with
the tenant's name prefix, and your `--hostname-prefix` in place of `tw-`),
instead of `tw-<workload>-<id>`. Other apps on the tailnet can call it as
`http://tw-<workload>/`, and the name stays across redeploys, `tw undeploy`
and deploy, and `tw down --purge`. Object nodes keep their ID-based names.
A workload that declares `"public"` routes keeps the old name, since its
public node already uses the workload's name for the public URL, and so
does a workload named like tailworks' own nodes (`mgmt`, `host…`).

Existing workload nodes are renamed in place at their next deploy, once
their host runs this release (hosts advertise the `workload-node-name`
feature). Anything that called a workload by its old
`tw-<workload>-<id>` name must switch to `tw-<workload>`; `tw ls` shows
the new name.

Operator action: upgrade the hosts, then redeploy a workload to move it to
its new name.

#### store-recover-5

`tw store recover <d1|kv> <name> --from-journal` rebuilds a KV namespace or
D1 database that handed over to replicated Durable Object storage from the
journal mgmt retired at the hand-over, for a store whose copy in the bucket
is lost or wrong (ADR-060). The store then holds what it held at the
hand-over. mgmt keeps a retired journal for 7 days, then deletes it (audited
as `store_journal_purge`); after that, recover answers
`store_journal_gone`.

Forcing a replicated workload onto a host without the DO bucket now says
in the placement message and in `--force-takeover`'s help that its
handed-over stores refuse service there.

#### store-rejournal-5b

`tw store rejournal <d1|kv|r2> <name>` rebuilds mgmt's journal of a store
that handed over to replicated Durable Object storage from its live copy,
and pins the store to journaling (ADR-060). It is the way back before
turning a DO bucket off: a host without the bucket then serves the store
from mgmt's journal instead of refusing it. `--release` removes the pin, so
the store hands over again. Audited as `store_rejournal` and
`store_rejournal_release`.

#### store-replicated-step3

KV namespaces and D1 databases in a workload whose Durable Object storage
is replicated to a bucket (`-do-bucket`) now leave mgmt's journal
(ADR-060). Each store hands over once: it catches up with the journal,
retires it, and from then on commits only to its own Durable Object
storage, which is in the bucket before a write is acknowledged. mgmt is off
their write and read path, and a D1 write runs once instead of a trial run
plus an apply. Without a bucket nothing changes.

R2 bucket indexes, stores of workloads with replicas, and stores in
workloads that stay on local disk keep journaling. `tw kv key get/list/put`
don't work on a handed-over namespace yet (`store_replicated`); `tw d1`
commands do. See docs/do-replication.md, "KV namespaces and D1 databases".

#### store-retire-step2

mgmt can now retire a platform store's journal: the groundwork for KV
namespaces and D1 databases living in replicated Durable Object storage
when the operator brings a DO bucket (ADR-060). Nothing retires a journal
yet; the store object that will do it comes in a later release.

A retired store's journal answers `store_replicated` to reads and appends,
from hosts and admins, and a host that meets it refuses the store's reads
and writes instead of serving its local copy. Only KV and D1 stores of a
workload without replicas can retire (`store_not_replicable` otherwise).
The first retire raises the database's minimum tw-mgmt version, so an
older tw-mgmt refuses to start rather than serve a retired journal, and a
retire is refused while an older tw-mgmt replica is live. `GET …/stores`
shows `retired`. New audit kind `store_retire`.

#### svc-default-750

A workload with `"replicas"` > 1 now gets the Tailscale Service
`svc:<workload>` by default when its `tailworks.jsonc` has no
`tailnet.service`: a Service is how several replicas share one name and
address. `"tailnet": { "service": false }` opts out; `true` or a name work
as before. `tw deploy` marks the Service line "(default for replicas > 1;
`tailnet.service: false` turns it off)", and when the Services scope or
the `autoApprovers.services` entry is missing, the deploy fails as it does
for an explicit Service, with `"service": false` added to the fix. On
Headscale the default doesn't apply. Single-instance workloads are
unchanged.

The `mcp` template now hosts a Service (`"service": true`), so other apps
call it at a stable `http://<app>/`; its policy comment grants the app cap
on `svc:<app>`. On a Headscale `tw`, `tw init --template mcp` leaves the
line out. The `ai-agent` template's grant stays on `tag:tw-wl-mcp`: its
service binding dials the workload node.

Operator action: existing workloads with `replicas` > 1 and no
`tailnet.service` get a Service at their next deploy. They need an OAuth
client with Services › Write and the `autoApprovers.services` entry
(`tw policy --apply` writes it), or `"tailnet": { "service": false }`.

#### svc-https-749

A workload with both `tailnet.service` and `tailnet.https` is now served on
`https://<service>.<tailnet>.ts.net/` too, with a certificate for the
Service's own name. tailworks terminates the TLS itself (not Tailscale's
serve), so the Worker still sees the real caller, and an `https://`
`request.url`. The Service definition lists `tcp:443` next to `tcp:80`
while `https` is on; `tw deploy` prints the `https://` Service URL, the
caller grant it and `tw policy` print for the `svc:` name covers both
ports, and the preflight warns about a caller whose grant to the Service
covers `tcp:80` but not `tcp:443`.

Such a workload is placed only on hosts that offer the new
`service-https` feature.

Operator action: upgrade the hosts before deploying a workload with both
settings, and add `"tcp:443"` to the `ip` of your callers' grants to the
`svc:` name.

#### triage-desk-template

A new template, `tw init <dir> --template triage-desk`: a support inbox
where an LLM agent triages tickets with tools and only proposes replies,
refunds and escalations, and a person on the tailnet approves, edits or
rejects each one. Decisions are recorded by tailnet identity, tagged nodes
can file tickets but not decide, and refund limits are checked in code.
Tickets, the agent's trace and the proposals live in D1 (the first template
that uses it), with migrations for the schema and demo data. The model is
an LLM gateway on the tailnet that speaks the Anthropic Messages API, such
as Aperture, when `vars.LLM_URL` is set; otherwise a scripted mock, so it
runs under `tw dev` and in its tests with no gateway.

#### tw-up-join-744

`tw up --join <file>` adds a machine as a host: run `tw host add <host-id>` where mgmt runs, install tw on the new machine, copy the join file there and run `tw up --join <host-id>.join.env`. That machine runs only the host agent (no mgmt, no OAuth client) under the same supervisor and login service as any `tw up`, and `tw status`, `tw doctor`, `tw logs --component hostd`, `tw down` and `tw upgrade` work there. `tw.json` records it as mode `joined`, so a plain `tw up` brings the same host back. `tw host add` now prints `tw up --join` as the step on the new machine; `tw-hostd -join-token-file` stays the low-level path for containers and hand-written units. `tw up --json` and `tw status --json` on a joined host carry `joinedTo` (mgmt's URL).

### Fixes

#### agents-tailnet-mcp-807

Cloudflare Agents SDK 0.35.0 and later refuse `addMcpServer` to an IP
literal in a private range, and every tailnet IP is in `100.64.0.0/10`, so
an agent that names its MCP server as `http://100.x.y.z/mcp` now fails with
"Blocked URL … is a private or local address". Name the server instead:
its MagicDNS name, the first label of it, or a Tailscale Service name
(`http://mcp/mcp`). The SDK checks only the host string, and tailworks
resolves the name in the agent's netmap, so the SDK's protection for
public routes stays on. The templates still pin agents 0.34.0, and none
of them uses an IP literal. `docs/COMPAT.md` lists it.

#### ai-agent-mcp-binding

The `ai-agent` template reaches its MCP server through a service binding
(`services: [{ "binding": "MCP", "service": "mcp" }]`) instead of the URL
`http://tw-mcp/mcp`, which never resolved: the `mcp` workload's node is not
named `tw-mcp`. Following the template's README now works with no `--var`.
`MCP_URL` is still there, empty by default, for an MCP server that isn't a
workload of your tenant. Under `tw dev` the agent now answers
`service_not_found` (there is no `mcp` workload) instead of
`peer_not_visible`. Apps made from the template before this release keep
their `MCP_URL` and need `--var MCP_URL=http://<mcp node from tw ls>/mcp`,
or the same `services` entry and code change.

#### approve-snippet

An app page's `GET /_tw/approvals` from someone with no
`github.com/rosskukulinski/tailworks/cap/approve` grant now returns the
grant to add (`snippet`), not only `cap_missing`. Every approvals
`snippet` is now a complete grant: the caller's identity as `src`, and the
node's real tags and ports (or `tag:tw-mgmt` for `tw approve` and the
admin UI) as `dst`, instead of a placeholder. The `refund-approval`
template's page shows it, with a link to docs/approvals.md.

#### do-ha-hostrm-542

`tw host rm --force` no longer kills a workload whose Durable Objects are
replicated to a bucket. It moves it to another host on the same bucket
first, the way `tw host drain` does, and reports it as moved. Before, the
workload stopped and, with its host gone, automatic failover never picked
it up again. If it can't move (no other live host on that bucket, or a
silent host's lease hasn't expired yet), nothing is removed: the command
fails with `host_workloads_unmoved` and the host stays cordoned.
`DELETE /v1/hosts/{id}?drain=true` gains `moved` in its result and the
`host_workloads_unmoved` error code.

#### fix-forkbomb-exec-hang

A container's process limit (`pids.max`) now scales with its memory: 4 per
MiB, at most 4096. Containers of 1 GiB or more keep 4096; a `lite` (256 MiB)
container now gets 1024 instead of 4096. With 4096, a fork bomb in a small
container ran its guest out of memory before it reached the limit, so the
runaway exec could hang until the caller's timeout, or the container died.
Now `timeout` and similar ends such an exec on time. Neighbours were never
affected.

#### headscale-mixed-clients-738

Known issue, now in docs/headscale.md: on Headscale v0.29.7, Tailscale
clients of different minor versions can't open connections to each other
(`tailscale ping` works, TCP doesn't). It's a Headscale bug and happens
without tailworks, but it means a 1.104 client can't reach tailworks nodes,
which are on the 1.106 line. On Headscale v0.29.7, run Tailscale 1.106 or
later on the machines that call your workloads. Tailscale tailnets aren't
affected.

#### imported-env-admission-355

A Worker that reaches its Durable Objects through
`import { env } from "cloudflare:workers"` (as the Agents SDK examples
`cross-domain` and `mcp-elicitation` do) can now create a new object of a
class listed in `tailnet.objects`, instead of getting
`403 create_not_admitted`. The imported `env` admits with the create ticket
of the request (or cron run, queue batch or service binding call) being
handled, read at the call, and only until its handler returns. At module
init, in an alarm, on a public or ticket-less request, or from a timer
still running after the handler returned, it still creates nothing
(docs/create-admission.md, "The imported env").

#### readme-quickstart-483

The README quick start is now three steps: install, `tw up` (which
prints the one policy line to paste and the OAuth client to create), and
`tw init hello && cd hello && tw deploy`. Every next-step hint agrees with
it: `install.sh` ends with `Next: tw doctor   then   tw up`; `tw up`,
`tw link` and the `not_up` error suggest `tw init hello && cd hello && tw
deploy` and plain `tw up`; `tw init` and `npm create tailworks` print `cd
<dir> && tw deploy` (it asks before writing the policy lines, so
`--apply-policy` is no longer needed on a terminal), then `tw dev` to try
it first. The whole policy snippet for pasting by hand moved to
docs/INSTALL.md.

#### status-list-errors

`tw status` on a linked machine no longer reports a list mgmt didn't
answer as empty. When the tenants, hosts or a tenant's deployments list
fails (for example a 503 `store_unavailable`), that line reads "unknown"
with the error, status is unhealthy and exits non-zero, and `--json` has
the error in `tenantsError`, `hostsError` or the tenant's
`deploymentsError` with `healthy: false`. Before, a failed request printed
"healthy · 0 deployments". mgmt's `GET /v1/deployments` likewise returns
the store error instead of leaving out a deployment it couldn't read.

#### upgrade-prerelease-711

`tw upgrade <version>` and `tw upgrade fleet <version>` keep a prerelease
suffix: `tw upgrade 0.6.0-rc.1 --plan` now plans 0.6.0-rc.1 (on an npm
install, `npm install -g tailworks@0.6.0-rc.1`) instead of 0.6.0.

## v0.6.0 (2026-12-09)

workerd 1.20261208.1.

### Breaking

#### agent-setup-dir-517

`tw agent setup [dir]` and `tw agent remove [dir]`: a directory argument
installs (or removes) the skills in that project, so `tw agent setup .`
replaces `tw agent setup --scope project --dir .`. With no argument they
work in your home directory, as before. A directory that is your home
directory is refused (run them with no argument for that), and an argument
that isn't a directory says to use `--agent <id>` to choose agents.

The `--scope` and `--dir` flags are gone, with no deprecation period: a
script that passes either now fails with "flag provided but not defined".
Replace `--scope project --dir <dir>` with `<dir>`, `--scope project` with
`.`, and drop `--scope user`.

#### email-import-refused

`tw deploy` and `tw dev` now refuse an app whose own code imports
`cloudflare:email`, with `not_supported`: "cloudflare:email is not
supported on tailworks yet (imported by <file>)". Before, the import
worked and only `new EmailMessage()` threw at run time. Email isn't
supported yet, so remove the import, or keep it out of the tailworks
build. "Own code" is any file outside `node_modules`, including workspace
and linked packages. A dependency's import under `node_modules` (the
Agents SDK imports `cloudflare:email` in its main module) still gets the
stub, as do pre-built (`no_bundle`, Vite-built) and `--wrangler` Workers,
where tailworks can't tell whose import it is.

#### feat-320-up-apply-policy

`--apply-policy` is now one flag with one rule everywhere it exists (`tw
up`, `tw tenant add`, `tw deploy`; `tw policy --apply`): tailworks shows
the lines it will add to the tailnet policy, asks, and writes them. `--yes`
skips the question and is required without a terminal or with `--json`.

**Breaking:** `--policy-apply` is gone from `tw up` and `tw tenant add`;
the flag is `--apply-policy`. And both now ask before writing, on Headscale
too, where they used to write without asking.

`tw up --apply-policy` now works on Tailscale: when the OAuth client has
the **Policy File › Write** scope, `tw up` adds the `tagOwners` and grants
tailworks needs instead of printing them for you to paste. It only ever
adds, and writes with `If-Match`, retrying once if the policy changed in
the meantime. A tag that is already in `tagOwners` keeps its owners.
Without the write scope nothing is written: `tw up` says why and goes on as
before. One line still has to be pasted first: `"tag:tw":
["autogroup:admin"]`, because the admin console only lets you tag an OAuth
client with a tag that exists.

`tw deploy --apply-policy` and `tw policy --apply` now also write the grant
that lets people call a new app, so the first `curl` works without a paste:
`autogroup:member` (every user of the tailnet) to the app's own tag on port
80. It is in the lines shown before the question, with a sentence saying
what it does. It is written only together with a new app's tag: never for a
tag your policy already defines, never when a grant of yours already
reaches the app or every node, and not on Headscale. To choose the callers
yourself, add your own grant to the app's tag first, or deploy without
`--apply-policy`. The mgmt API's policy-apply answer has a new
`callerGrant` field.

Operator action: in scripts, replace `--policy-apply` with `--apply-policy
--yes` on `tw up` and `tw tenant add`. If you don't want every user of the
tailnet to reach new apps, don't pass `--apply-policy` to `tw deploy`
unattended, or add your own caller grant before the first deploy.

#### sdk-self-workload

`ctx.tailnet.self()` now answers `workload` (the workload's name) and
`deploymentId` too, and the `refund-approval` template reads its
`tw approve <app> <id>` hint from it: its wrangler.jsonc has no
`vars.APP_NAME` any more, and `tw init` no longer rewrites that var.

`@tailworks/tailnet` drops the parts of on-behalf-of (RFC §4.6) that were
never built, so tool servers can't trust fields that carry no verified data:
`Caller.actingFor` (always `undefined`), `Caller.chain` (always the caller
alone) and `ctx.tailnet.forward()` (a `fetch` with the headers copied) are
gone from the types. Migration: use `caller.nodeId` / `caller.tags` instead
of `chain[0]`, and replace `ctx.tailnet.forward(request, url)` with
`ctx.tailnet.fetch(new Request(url, request))`. Already deployed apps keep
working: the host runtime still answers `forward()` for one more minor
release. In `@tailworks/mcp`, error details no longer carry `chain`, and a
grant that limits a tool to `groups` still denies it (no caller can show a
group until on-behalf-of is built).

The `node-workflow` template no longer sets `node.health`: any HTTP answer
on `/` already counts as up.

#### simplify-cli-flag-removals

Five flags that did nothing useful are gone:

- `tw notify set --events`: it only ever accepted its own default,
  `approval_requested`. Drop the flag. The API's `events` field and the
  `events` line in `tw notify` are unchanged; the flag comes back when a
  second event exists.
- `tw types --remote` and `tw types --tenant`: `tw types` now declares only
  the secret names in `.dev.vars`, `.dev.vars.example` and the wrangler
  config's `secrets.required`, so its output is the same on every machine
  and `--check` is reliable in CI. The secrets comment in
  `worker-configuration.d.ts` no longer mentions `--remote`, so run
  `tw types` once if you commit that file and it declares secrets.
- `tw init --keep-tags`: it only ever kept the Durable Object class tags
  (the workload tag was always renamed after the app). Use
  `--object-tags [<Class>=]<tag>`, or edit `tailnet.objects` in
  tailworks.jsonc.
- `tw docs ls --limit` and `tw docs show --limit`: `--limit` is a
  `tw docs search` flag only.
- `tw-hostd -default-tier`: it was not an isolation floor (a deployment's
  or tenant's tier overrode it, and mgmt placement never saw it). It is
  hidden from `-help` for this release: `-default-tier process` is ignored
  with a warning, and `-default-tier microvm` stops tw-hostd at startup
  rather than quietly running unlabelled deployments in the process tier.

Operator action: if a host's service unit passes `-default-tier microvm`,
run `tw tenant set <tenant> --tier microvm` (or set `"tier": "microvm"` in
each app's tailworks.jsonc) and remove the flag before upgrading. If you
used `tw types --remote`, run `tw types` and add any missing secret names
to `.dev.vars.example` (placeholder values only) or `secrets.required`;
`tw secret ls --json` lists a workload's secrets in mgmt.

#### simplify-kill-logs-audit

Three day-2 commands now do the useful thing with no flags.

- `tw kill <object>` kills the object and its sub-agents (it cascades by
  default). `--cascade` is still accepted; `--cascade=false` kills only the
  object, and the reaper kills its sub-agents within seconds, as before.
  The cascade is now recorded in the audit trail as your kill (with your
  `--reason`), not the reaper's. `tw kill` still does not ask for
  confirmation.
- `tw logs` with no workload shows your app: the app in the current
  directory, else the tenant's only deployed workload (previews and
  replicas count as their workload). With several workloads it fails
  `bad_request` and lists one `tw logs <workload>` per workload. It no
  longer prints `hostd.log`, and it now works the same way from a linked
  machine. With `--json`, `logs.line` events carry `component` only for
  `--component`.
- `tw audit` with no object or mode shows the tenant's newest 50 records
  (`-n` for more), oldest first, still verified. When older records exist
  it says so and points at `tw audit --all`; with `--json` the result has
  `"truncated": true`. An object, `--human`, `--trace` and `--all` still
  list every record.

Operator action: scripts that read the host daemon's log with a bare
`tw logs` must pass `--component hostd`.

#### simplify-netd-state-containers-docs

Release tarballs (and the npm platform packages made from them) no longer
ship `bin/tw-netd`. Nothing ran it: tw-hostd links netd as a library and
runs one registry per tenant in its own process, and `tw doctor` checks only
tw-mgmt and tw-hostd. The tarball is about 10 MB smaller compressed.
`cmd/tw-netd` stays in the source tree as the netd test harness for
`make e2e-local`.

`tw up` no longer passes `<state>/tenants` in hostd's sandbox deny list:
nothing writes that directory (tenant state is in `<state>/hostd/tenants`,
which stays denied). docs/INSTALL.md has one table of what is in
`~/.tailworks`, which entries `tw backup` holds and what uninstall removes.

Operator action: none, unless a script of yours runs or copies
`bin/tw-netd` from a release. An upgraded install keeps the old
`bin/tw-netd` only in `bin.prev/`.

#### tenant-add-simplify

`tw tenant add` is simpler:

- It no longer takes `--registrations-per-minute`. Set the throttle after
  adding the tenant with `tw tenant set <tenant> --registrations-per-minute N`
  (the tenant starts at the default 200/min, and nothing registers before
  its first deploy). The flag was also silently ignored when the tenant
  already existed. Scripts that passed it now fail with "flag provided but
  not defined". The API field is unchanged.
- Without `--oauth-client-file`, on a terminal, it asks for the tenant
  tailnet's OAuth client secret the way the first `tw up` does and saves it
  to `~/.config/tailworks/<tenant ID>-oauth.env` (0600), reusing that file
  on later runs. This works only on the default state dir and without
  `--json` or `--owner-tag`; elsewhere the flag is still required. A pasted
  client that already serves the operator or another tenant is refused
  (`state_conflict`), and one that can't get a token isn't saved.
- It asks a tenant tailnet only for what it needs. On Tailscale it writes
  nothing: it checks that the owner tag (`tag:tw`, or `--owner-tag`) is in
  `tagOwners` and prints the line to add if not. It never adds
  `tag:tw-mgmt`, `tag:tw-host` or the host and mgmt grants (those nodes live
  on the operator's tailnet), and `--owner-tag` no longer adds
  `autogroup:admin` to an existing tag. On Headscale it wants only
  `"tag:tw": []`, which `--apply-policy` writes after asking.

#### tw-docs-console

`tw docs` now carries the guides only (`docs/*.md`, the README, CHANGELOG
and SECURITY). The API contract (`docs/contracts/`) and the design records
(`docs/design/`, the RFC and the ADRs) are no longer built into the CLI:
`tw docs show design/…` or `contracts/…` answers `not_found` with the
GitHub URL of the file in its fix. The `tw` binary is about 0.7 MB smaller.

`tw link` and `tw whoami` print the admin console URL (`console
<endpoint>/ui/`) and return it as `console` in `--json`. `tw whoami` prints
it only to an identity the console admits: an admin or tenant admin gets
`/ui/`, an approver who is neither gets the approvals page
(`/ui/approvals`). Neither prints it for a `tw link --tsnet` machine, whose
browser can't reach mgmt.

#### unlisted-do-plain

A Durable Object class that `tailworks.jsonc` leaves out of `tailnet.objects` is now internal (`"node": false`): a plain Durable Object, as on Cloudflare, with `idFromName`, `get(id)` and `newUniqueId`, and its storage under `<Class>`. This is what a project with only a wrangler config already got; before, any `tailworks.jsonc` (even one with only `tailnet.tags`) turned every unlisted class into a facet with no node, its storage under `Host_<Class>`. `tw` applies the default when it packs the app, so an app deployed by an older `tw` keeps running as it was until you redeploy it. `tw deploy` now says that such classes share the workload node. The `mcp` template no longer lists `TwBudget`. An unlisted class's `ctx.tailnet.connect()` now needs the class listed. With no node, an unlisted class needs no create admission, so Agents SDK apps that reach their agents through the imported `env` (Cloudflare's `cross-domain` and `mcp-elicitation` examples) now run unchanged.

Operator action: before redeploying an app with an unlisted class whose objects store data, list the class in `tailnet.objects` with `tags` to keep it in facet mode and keep its `Host_<Class>` storage; otherwise its objects start empty.

#### upgrade-fleet-rollback-486

`tw upgrade` has one job per subcommand now, and a rollback command.

- `tw upgrade [<version>]` upgrades this machine, with the flags that
  matter there (`--from`, `--plan`, `--yes`, `--allow-unsigned`;
  `--prefix`, `--health-timeout` and `--no-rollback` under Advanced). On a
  linked machine it still upgrades the fleet, and refuses the local-only
  flags with `bad_request` naming `tw upgrade fleet`.
- `tw upgrade fleet [<version>]` plans and runs a fleet upgrade (`--hosts`,
  `--canary`, `--soak`, `--settle`, `--no-wait`), and `tw upgrade fleet
  status|pause|resume|abort [<run-id>]` controls the run.
- `tw upgrade import` and `tw upgrade releases` replace `release import`
  and `release ls`. `tw upgrade import <version>` downloads the release's
  `SHA256SUMS`, checks `SHA256SUMS.sig` against the pinned release keys
  (always), downloads the tarball for each platform the self-upgrading
  hosts run (`--platform` names them instead), and imports it. Nothing
  fetches a release implicitly.
- `tw upgrade rollback [<backup-dir>] [--restore]` puts the release
  `install.sh` kept as `.prev` back, with tailworks stopped, restarted and
  health-checked. It restores the store too (the newest backup `tw upgrade`
  took of the previous release, then the restore fence) when the previous
  tw-mgmt can't open the store, or with `--restore`; then it asks you to
  type `rollback`. It keeps the current state in
  `<state>/backups/<time>-before-rollback` first. It replaces the five-step
  "roll back by hand" sequence, and every error and doc that printed it.

**Breaking:** the old spellings (`--fleet`, `status|pause|resume|abort`
straight after `tw upgrade`, and the `release` command) still work for this
release, hidden, and print the new spelling on stderr; they go away in the
next one. In `schema/cli.schema.json`, `$defs/release ls` is now
`$defs/upgrade releases`, `$defs/release import` is `$defs/upgrade import`,
and `$defs/upgrade rollback` is new.

Operator action: in scripts, replace `tw upgrade --fleet` with `tw upgrade
fleet`, `tw upgrade status|pause|resume|abort` with `tw upgrade fleet
status|pause|resume|abort`, and the `release ls|import` command with
`tw upgrade releases|import`.

### Security

#### fix-331-cert-race

A newly created object's first outbound calls now carry its caps limit
(#331). A node can send as soon as it has joined the tailnet, a moment
before mgmt has its ready report and has issued its node certificate. A
receiver that looked the new object up in that window found no
certificate and then remembered that answer for 60 s. For that minute it
treated the object as a plain tailnet node: a sub-agent spawned with
narrower caps than its tag's grants could use the difference, and
`getCaller().tw` was missing, so calls that need it (a service binding's
named entrypoint or RPC method) were refused.

Now hostd holds a new object's outbound calls (`fetch()`, `connect()`, a
Node app's proxy, service bindings) until mgmt has accepted its ready
report, so the receiver finds the certificate on the first call. This adds
up to one mgmt round trip to an object's first call. If the report has
not completed after 20 s, or it failed, the call fails with
`identity_pending` and is not sent without the limit. A failed report is
sent again on a later call. Receivers also keep a "not a tailworks object"
answer for 2 s instead of 60 s.

#### fix-334-side-channel-doctor

`tw doctor` has a new `side_channels` check (Linux). It reads the kernel's
CPU vulnerability report (`/sys/devices/system/cpu/vulnerabilities/*`),
the SMT state, the kernel command line (`mitigations=off`, `nosmt`) and
KSM, and warns on a `Vulnerable` entry, SMT on, `mitigations=off` or KSM
on, saying when it matters: when the host serves more than one tenant,
runs a Node-tier workload or offers the microVM tier. It never fails the
run and nothing refuses a second tenant on it. On macOS it reports that the
posture can't be read and that a macOS host is development-grade for
tenants that don't trust each other. docs/security-model.md ("Side
channels"), docs/INSTALL.md (the microVM tier) and the threat model say
what tailworks relies on the host operator for (issue #334).

#### fix-335-dev-inspector-origin

`tw dev --inspector-port` no longer lets a web page attach to the
debugger (red-team H-dev-inspector, #335). The inspector proxy now
accepts only a `Host` of `127.0.0.1`, `localhost` or `[::1]` with its
port (else `421`), and only a debugger's `Origin` (`devtools://`,
`chrome-devtools://`, `vscode-webview://`, `vscode-file://`) or its own
loopback origin (else `403`). Chrome DevTools and VS Code attach as
before. Only your app's isolate (`workerd: worker tenant`) is listed and
reachable; tailworks' own `platform` and `deny` isolates are not.

workerd's own inspector port, which the proxy forwards to, still checks
neither header. docs/dev-debugging.md ("Who may connect") describes what
remains.

#### fix-336-workerd-env

A process-tier workerd no longer inherits tw-hostd's environment. Under a
foreground `tw up` that environment is the operator's shell (cloud
credentials, API tokens, `SSH_AUTH_SOCK`); under `--service` it is the
service manager's. Tenant JavaScript could never read it, but code that
escapes V8 could, and egress is on by default. workerd now gets a list hostd
builds from nothing, as a Node app already did: only `TZ`, and only when
hostd has one, on every sandbox (Seatbelt, Landlock, none). `tw doctor`'s
workerd probe runs with the same list. The microVM guest already gave its
workerd a fixed environment and is unchanged.

Workers see one difference: with no `LANG`/`LC_*`, the default `Intl`
locale is `en-US` on every host (as on Cloudflare), where before it
followed the operator's shell. The time zone is unchanged: `TZ` is passed
through, and without it workerd reads the host's `/etc/localtime` as before.

#### fix-337-experimental-flags

A deployment whose `compatibility_flags` list a flag workerd marks
experimental (`unsafe_module`, `rtti_api`, `precise_timers`, …) is now
refused with `403 experimental_flag` (red-team H-compat-flags, #337).
Every workerd tailworks starts runs with `--experimental` for its own
platform worker, and a tenant's flags reached it unfiltered, so those
flags, and every experimental flag a workerd release adds, were
tenant-selectable: `unsafe_module` gave tenant code `workerd:unsafe` and
string eval in its own isolate. Nothing left the tenant's own process.
mgmt refuses the deploy and its dry run (`tw deploy`'s preflight) from
the known list of the pinned workerd's experimental flags, and a host
refuses the generated config from that list and from the pinned workerd
itself, so a flag a future bump brings is caught too. Stable flags
(`nodejs_compat` among them) are unaffected.

Operator action: none unless an app of yours sets an experimental flag:
it fails to deploy with `experimental_flag` until the flag is removed. To
keep running such apps, start the host with `tw up
--allow-experimental-flags` (or `tw-hostd -allow-experimental-flags`); the
host then advertises the new `experimental-flags` feature and mgmt places
those deployments only on hosts that have it.

#### fix-339-egress-port25

Internet egress to **TCP port 25** is now refused by default
(`internet_port_refused`, audited as `deny`), on every path that names a
port: `connect()`, `node:net`, the Node tier's CONNECT, and a `fetch()` to
`http://host:25/`. Internet flows leave from the host's own address, so
mail relayed from a workload (a prompt-injected agent, say) would come from
you. Authenticated submission (465, 587) and every other port are
unchanged. Containers' `enableInternet` applies the same rule.

To allow a relay, name it with the port in `tailnet.egress.internet`:
`["smtp.example.com:25"]`. Any entry may now carry a `:port` (`"*:25"`,
`"203.0.113.0/24:25"`, `"[2001:db8::1]:25"`); an entry with a port covers
that port only, and an entry without one covers every port except 25. A
bad port in an entry fails the deploy.

What is deliberately not bounded: how many internet flows a workload opens
per unit of time (docs/limits.md "Limits that don't exist"; #339).

Operator action: a bundle whose `tailnet.egress.internet` names a port is
placed only on hosts that offer the `internet-ports` feature (an older host
would read the entry as a name that matches nothing); upgrade the hosts
first. A workload that relays mail on port 25 today needs the entry and a
redeploy, or it gets `internet_port_refused` once its host runs this
release.

#### fix-342-landlock-deny-layout

On Linux, the process-tier sandbox (Landlock) could not keep tenant code
out of tailworks' state or a tenant's credential file when an operator had
placed them under a directory the sandbox lets every workload read: `/usr`,
`/lib`, `/bin`, `/sbin`, `/etc`, `/opt`, `/nix/store` or
`/run/current-system` (for example `--state-dir /opt/tailworks`, or an
OAuth client file in `/etc/tailworks/`). Landlock has no deny rules, so
hostd's deny list was documentation there. Default installs (`~/.tailworks`,
`~/.config/tailworks/oauth.env`) were not affected; macOS was not affected.

tailworks now refuses such a layout with `sandbox_layout_unsafe`: `tw up`,
`tw tenant add|set`, `tw-hostd` at start and when it first serves a
tenant, and the sandbox launcher itself before it applies a profile whose
deny list it could not honour. `tw doctor`'s `sandbox` check probes the
real paths (state dir, run dir, every tenant's credential file, the home
dir) under the sandbox and names the one a workload could read, instead of
only a temp canary and the home dir.

Operator action: on a Linux host, if `tw up` or `tw doctor` now reports
`sandbox_layout_unsafe`, move the named path outside those directories
(`tw up --state-dir /var/lib/tailworks`; `tw tenant set <tailnet>
--oauth-client-file ~/.config/tailworks/oauth.env`) and restart. See
docs/errors.md#sandbox_layout_unsafe.

#### fix-347-binding-wire

A Worker's or Durable Object's `fetch()` can no longer forge a service
binding call (red-team H-binding-wire, #347). `Tailworks-Binding` is the
header a call to a named entrypoint or an RPC method carries between
hosts. Before, tenant code could set it on a plain `fetch()` to another
workload of its tenant and run that workload's named entrypoints and RPC
methods without declaring a `services` binding. The platform and hostd
now remove the header from tenant requests. The callers are still limited
to tailworks nodes of the same tenant that the tailnet policy lets reach
the target.

One path remains, and the docs now say so: code that opens a raw socket to
the target (`connect()`, or a Node app) can write the header itself. Within
a tenant, the grant is the authorization, not the binding declaration. An
entrypoint that must not be open to every workload of the tenant should
check `getCaller()` (docs/wrangler.md, service bindings).

#### fix-348-r2-group

A workload that is not a replica can no longer be deployed under a
replica's name (red-team H-r2group, #348). Replica *n* of `web` is the
workload `web--r<n>`, and a replica shares its workload's stores, secrets
and R2 objects. tw-hostd tells a replica by its name when it stores R2
object bytes, while tw-mgmt goes by the deployment record. For a separate
workload named `web--r2` the two disagreed: its bucket's index was its
own, but its bytes were stored with `web`'s. Nothing could read or delete
another workload's objects through this, and it is now ruled out: a deploy
of such a name (n ≥ 2), or a preview alias that makes one
(`--preview-alias pr7--r2`), is refused with `409 replica_conflict`, at
the deploy and at its dry run. Replicas themselves deploy as before.

The API is unchanged except that `replica_conflict` has this new cause.

Operator action: none for most installs. If you run a workload of its own
whose name ends in `--r<n>` (`tw ls`), it keeps running and keeps
deploying while it is live, but rename it when you can: deploy it under a
new name, move its data, and undeploy the old one. Once undeployed, the
old name can't be deployed again.

#### workerd-1.20261208

The pinned workerd moves from 1.20261121.1 to 1.20261208.1, which carries
V8 15.9.128.39 (Chrome 159). The old pin's V8 15.8 was a milestone behind
Chrome stable (159.0.8154.58, 2026-12-08), so this picks up the V8 security
fixes Chrome 159 shipped (#702).

Other workerd changes apps may notice: WebSocket `send()` throws
`InvalidStateError` while connecting and sends a `Blob` as a binary message
(cloudflare/workerd#8845, #8850); `node:http`'s `statusMessage` defaults to
the status code's reason phrase (#8764); `console.count()` and
`console.time()` convert labels to strings (#8843); SubtleCrypto rejects
`SharedArrayBuffer`-backed views (#8775); `node:util` gains
`MIMEType.parse()` (#8108). `rpc_dispose_cancels_call` is no longer
experimental, and `internal_new_http_client` is a new experimental flag that
tailworks refuses like the others. Apps don't need changes.

On Linux, the process-tier sandbox now lets workerd read
`/sys/devices/system/node`: workerd's allocator reads the NUMA topology at
startup since cloudflare/workerd#8650 and aborts when Landlock refuses it.

Python Workers on the current compatibility dates now load Pyodide bundle
`pyodide_314.0.6_2026-08-17_13` (was `_12`). Hosts fetch it on first use,
and the microVM guest image carries it.

Operator action: workerd moves to 1.20261208.1.

### Upgrade actions

#### agent-setup-dir-517

`tw agent setup [dir]` and `tw agent remove [dir]`: a directory argument
installs (or removes) the skills in that project, so `tw agent setup .`
replaces `tw agent setup --scope project --dir .`. With no argument they
work in your home directory, as before. A directory that is your home
directory is refused (run them with no argument for that), and an argument
that isn't a directory says to use `--agent <id>` to choose agents.

The `--scope` and `--dir` flags are gone, with no deprecation period: a
script that passes either now fails with "flag provided but not defined".
Replace `--scope project --dir <dir>` with `<dir>`, `--scope project` with
`.`, and drop `--scope user`.

#### api-audience-r2-list

`GET /v1/tenants/{id}/workloads/{workload}/stores/r2/{name}/objects`
lists an R2 bucket's live objects (`admin|tenant:data`, paged with
`limit`/`cursor`, filtered by `prefix`). mgmt folds the bucket's index
itself, so `tw r2 object ls` no longer pages the raw journal. An index
entry written by a newer tailworks is `409 version_skew`.

The API contract (`docs/contracts/mgmt-api.md`) now has two route tables:
the operator API, and the host protocol (the routes only `tw-hostd`
calls). Role strings in `api/openapi.yaml` are in one order
(`admin|host|…`); what each role may call is unchanged.

Operator action: upgrade tw-mgmt before (or with) the CLI. `tw r2 object
ls` against an older tw-mgmt fails with `not_found` and says to upgrade
mgmt.

#### api-deprecate-object-cert

`GET /v1/objects/{id}/certificate` is deprecated. It returns the same node
certificate as `GET /v1/certificates/{stableNodeID}?tenant=`, which is now the
only route tailworks itself calls (the admin UI's object page switched to it;
hostd already used it). The deprecated route still works, and its responses
carry a `Deprecation` header and a `Link` to the replacement
(`rel="successor-version"`). It will be removed no earlier than two releases
from now, with a Breaking note.

Operator action: scripts that call `GET /v1/objects/{id}/certificate` should
read the object's `stableNodeID` and `tenantID` (`GET /v1/objects/{id}`) and
call `GET /v1/certificates/{stableNodeID}?tenant=<tenantID>` instead.

#### audit-hide-plumbing-406

`tw audit` hides plumbing records by default: keys, credentials and
configuration released to a host (`credential`, `secret_release`,
`telemetry_release`, `volume_key`, `obo_root`, `remint`, `revoke`), pool
and container bookkeeping (`transfer`, `container_reserve`,
`container_release`, `image_pin`) and upgrade and purge steps
(`upgrade_step`, `release_artifact`, `tenant_purge_host`). The footer says
how many it hid, by kind; `-n` counts only the records shown. `--all`
(alone, or with an object, `--human` or `--trace`) or the new
`--kind <kind>` shows them. `tw audit --json` is unchanged and has every
record, as do `GET /v1/audit` and the audit log itself. The admin
console's audit page hides the same kinds without an event filter and
links to the page with them. `tw audit --trace <id> --all` now lists the
trace (it listed the whole tenant).

#### audit-who-did-what

The audit trail leads with who did what. `tw audit`'s one-line help is
"who did what, when and why", and its footer is a quiet
`N records · chain verified` when every chain verifies (per-chain detail
appears only for a failure or a retention-pruned chain; a failure still
prints `chain NOT VERIFIED: …` and exits `audit_unverified`). Scripts that
matched `chain verified: N records` should match `chain verified` or use
`tw audit --json` (`verified`). The admin console shows the audit chain
on the overview and object pages only when it fails verification, and the
audit page's integrity card sits below the records unless a chain fails,
when it moves to the top. `GET /v1/audit/verification` and the
`audit_unverified` error code are unchanged.

#### containers-build-ctx

Containers: `tw deploy` honours wrangler's `image_build_context` and `image_vars` (and `build_context`/`build_vars` on a named image): the build context, and `--build-arg`s (their values are not echoed). Before, the context was always the Dockerfile's directory and the vars were dropped silently. Other `containers` keys tailworks ignores (`rollout_*`, `constraints`, …) now get one warning line each. `tw doctor` has a `containers` row saying whether this host offers containers and, if not, why; `tw up`'s tier line says `, containers` or `; containers off: see tw doctor`; `tw deploy`'s `no_host` (no host to build images for) lists the live hosts and their tiers instead of suggesting `tw host setup --microvm`; and `tw deploy` checks `docker buildx version` before building.

#### dev-port-473

`tw dev` honours the wrangler config's `dev.port`, as `wrangler dev`
does (#473). The port is `--port`, else `dev.port`, else 8787. A port you
chose fails when it is busy; when you chose none and 8787 is busy,
`tw dev` takes a free port and prints one line naming both. `dev.ip`,
`dev.local_protocol` and `dev.host` stay ignored: `tw dev` serves plain
HTTP on 127.0.0.1 only. The busy-port error now also suggests
`tw dev --port 0`.

#### feat-320-up-apply-policy

`--apply-policy` is now one flag with one rule everywhere it exists (`tw
up`, `tw tenant add`, `tw deploy`; `tw policy --apply`): tailworks shows
the lines it will add to the tailnet policy, asks, and writes them. `--yes`
skips the question and is required without a terminal or with `--json`.

**Breaking:** `--policy-apply` is gone from `tw up` and `tw tenant add`;
the flag is `--apply-policy`. And both now ask before writing, on Headscale
too, where they used to write without asking.

`tw up --apply-policy` now works on Tailscale: when the OAuth client has
the **Policy File › Write** scope, `tw up` adds the `tagOwners` and grants
tailworks needs instead of printing them for you to paste. It only ever
adds, and writes with `If-Match`, retrying once if the policy changed in
the meantime. A tag that is already in `tagOwners` keeps its owners.
Without the write scope nothing is written: `tw up` says why and goes on as
before. One line still has to be pasted first: `"tag:tw":
["autogroup:admin"]`, because the admin console only lets you tag an OAuth
client with a tag that exists.

`tw deploy --apply-policy` and `tw policy --apply` now also write the grant
that lets people call a new app, so the first `curl` works without a paste:
`autogroup:member` (every user of the tailnet) to the app's own tag on port
80. It is in the lines shown before the question, with a sentence saying
what it does. It is written only together with a new app's tag: never for a
tag your policy already defines, never when a grant of yours already
reaches the app or every node, and not on Headscale. To choose the callers
yourself, add your own grant to the app's tag first, or deploy without
`--apply-policy`. The mgmt API's policy-apply answer has a new
`callerGrant` field.

Operator action: in scripts, replace `--policy-apply` with `--apply-policy
--yes` on `tw up` and `tw tenant add`. If you don't want every user of the
tailnet to reach new apps, don't pass `--apply-policy` to `tw deploy`
unattended, or add your own caller grant before the first deploy.

#### feat-321-node-budget

tailworks now says how many tailnet nodes an app uses. `tw policy` and
`tw deploy`'s preflight print an estimate line (for example "1 workload
node + 1 node per Room object") with the tenant's live node count;
`tw ls` has a `NODES` line and `tw doctor` a `node_budget` check. All of
them warn when the tenant's nodes are within 80% of its `maxObjects` or of
its hosts' node capacity (`tw-hostd -capacity-nodes`). With `--json`,
`tw policy`, `tw deploy` and `tw ls` carry the same numbers in a new
`nodes` field.

Every node is a device on your tailnet, so your Tailscale plan's device
limit applies. docs/limits.md has a new "Tailnet node budget" section with
the counting rule, and docs/recipes.md says when to give a Durable Object
class its own node and when to set `"node": false`.

#### fix-337-experimental-flags

A deployment whose `compatibility_flags` list a flag workerd marks
experimental (`unsafe_module`, `rtti_api`, `precise_timers`, …) is now
refused with `403 experimental_flag` (red-team H-compat-flags, #337).
Every workerd tailworks starts runs with `--experimental` for its own
platform worker, and a tenant's flags reached it unfiltered, so those
flags, and every experimental flag a workerd release adds, were
tenant-selectable: `unsafe_module` gave tenant code `workerd:unsafe` and
string eval in its own isolate. Nothing left the tenant's own process.
mgmt refuses the deploy and its dry run (`tw deploy`'s preflight) from
the known list of the pinned workerd's experimental flags, and a host
refuses the generated config from that list and from the pinned workerd
itself, so a flag a future bump brings is caught too. Stable flags
(`nodejs_compat` among them) are unaffected.

Operator action: none unless an app of yours sets an experimental flag:
it fails to deploy with `experimental_flag` until the flag is removed. To
keep running such apps, start the host with `tw up
--allow-experimental-flags` (or `tw-hostd -allow-experimental-flags`); the
host then advertises the new `experimental-flags` feature and mgmt places
those deployments only on hosts that have it.

#### fix-339-egress-port25

Internet egress to **TCP port 25** is now refused by default
(`internet_port_refused`, audited as `deny`), on every path that names a
port: `connect()`, `node:net`, the Node tier's CONNECT, and a `fetch()` to
`http://host:25/`. Internet flows leave from the host's own address, so
mail relayed from a workload (a prompt-injected agent, say) would come from
you. Authenticated submission (465, 587) and every other port are
unchanged. Containers' `enableInternet` applies the same rule.

To allow a relay, name it with the port in `tailnet.egress.internet`:
`["smtp.example.com:25"]`. Any entry may now carry a `:port` (`"*:25"`,
`"203.0.113.0/24:25"`, `"[2001:db8::1]:25"`); an entry with a port covers
that port only, and an entry without one covers every port except 25. A
bad port in an entry fails the deploy.

What is deliberately not bounded: how many internet flows a workload opens
per unit of time (docs/limits.md "Limits that don't exist"; #339).

Operator action: a bundle whose `tailnet.egress.internet` names a port is
placed only on hosts that offer the `internet-ports` feature (an older host
would read the entry as a name that matches nothing); upgrade the hosts
first. A workload that relays mail on port 25 today needs the entry and a
redeploy, or it gets `internet_port_refused` once its host runs this
release.

#### fix-342-landlock-deny-layout

On Linux, the process-tier sandbox (Landlock) could not keep tenant code
out of tailworks' state or a tenant's credential file when an operator had
placed them under a directory the sandbox lets every workload read: `/usr`,
`/lib`, `/bin`, `/sbin`, `/etc`, `/opt`, `/nix/store` or
`/run/current-system` (for example `--state-dir /opt/tailworks`, or an
OAuth client file in `/etc/tailworks/`). Landlock has no deny rules, so
hostd's deny list was documentation there. Default installs (`~/.tailworks`,
`~/.config/tailworks/oauth.env`) were not affected; macOS was not affected.

tailworks now refuses such a layout with `sandbox_layout_unsafe`: `tw up`,
`tw tenant add|set`, `tw-hostd` at start and when it first serves a
tenant, and the sandbox launcher itself before it applies a profile whose
deny list it could not honour. `tw doctor`'s `sandbox` check probes the
real paths (state dir, run dir, every tenant's credential file, the home
dir) under the sandbox and names the one a workload could read, instead of
only a temp canary and the home dir.

Operator action: on a Linux host, if `tw up` or `tw doctor` now reports
`sandbox_layout_unsafe`, move the named path outside those directories
(`tw up --state-dir /var/lib/tailworks`; `tw tenant set <tailnet>
--oauth-client-file ~/.config/tailworks/oauth.env`) and restart. See
docs/errors.md#sandbox_layout_unsafe.

#### host-rm-force-offers

`tw host rm --drain` is now `tw host rm --force`. It kills the host's
objects and releases its leases, which loses whatever they kept on that
host, so it should not share a name with `tw host drain`, which moves
workloads off without losing data. `--drain` still works for now, marked
"deprecated: same as --force". The API is unchanged
(`DELETE /v1/hosts/{id}?drain=true`).

mgmt's `lease_held` message for a workload pinned away from a live host
now says to redeploy with `--replace` (or `tw host drain <id>`), and
suggests `tw host rm <id> --force` only for a host that is gone for good.
The `takeover_unconfirmed`, `host_identity_mismatch`, `exists` and
`host_holds_leases` hints say `--force` too. An older tw CLI that reads one
of these hints doesn't know `--force` yet: use `--drain` there.

`tw host ls` calls its `TIERS` column `OFFERS` (a host offers isolation
tiers and, if it can, containers: containers are not a tier), makes it wide
enough for `process,microvm,containers`, and adds an `ARCH` column. With
`--json` each host also has `arch` and `features`. `tw status`'s host line
and the admin UI say "offers" too. The docs call the Node.js runtime the
Node runtime rather than the Node tier.

#### image-cache-cap

The converted container image cache is now capped at 20 GiB by default
(`tw-hostd -container-image-cache-max-mib`, default 20480; `tw up` passes
the same value). It used to have no cap, so every redeploy of a changed
Dockerfile left another converted image on disk for good. Past the cap the
least recently used images that no running container uses are removed and
pulled again on their next start. The image a start has just converted is
held before the cache is trimmed, so it is never the one removed, even when
it alone is larger than the cap (#476).

Operator action: none. To keep the old behaviour, start `tw-hostd` with
`-container-image-cache-max-mib 0` (no cap).

#### init-starting-points

`tw init` now presents four starting points, `hello` (the default),
`agent`, `mcp` and `static-site`, in its help, `tw help` and the README.
The other templates (`ai-agent`, `refund-approval`, `lock`,
`node-workflow`, `python`) are demos, patterns and other runtimes; they
are listed by the new `tw init --list` (with `--json`: `{"templates":
[{name, purpose, needs, guide, starting_point}]}`) and linked from their
guides. Every template name is still accepted by `--template`.

After creating an app, `tw init` (and `npm create tailworks` without `tw`
installed, in its `npx tailworks` form) prints the same two next steps
for every template: `cd <dir> && tw dev` to try it here with no tailnet,
then `tw deploy --apply-policy`, which shows the policy lines it needs,
asks, writes them and deploys. `node-workflow` still runs `npm install`
first, and `ai-agent` still says its tools need the `mcp` template.

#### jsonc-drifts

`tailworks.jsonc` fixes. `tailnet.egress.via: "exit-node"` is accepted by
`tw dev` and `tw deploy`: the schema refused it as an unknown key, though
hostd and mgmt already read it. A deploy with it still fails with
`feature_unavailable` until a host offers exit-node egress.

`public.limits`: an unset `burst` (`ipBurst`) now follows `rps` (`ipRps`):
two seconds' worth of the rate, never below the default (100, or 20 per
client IP) and never above the ceiling. A deployed workload with `rps`
above 50 (or `ipRps` above 10) and no burst gets a larger burst when its
mgmt is upgraded; nothing gets a smaller one.

The wrangler templates no longer repeat `name` in `tailworks.jsonc`: the
wrangler config's `name` names the workload. When both files set a name and
they differ, `tw deploy` and `tw dev` print a note saying which wins
(tailworks.jsonc, as before). They also note a workload tag
`tag:tw-wl-<other>` named after a different app, as a copied and renamed
app has, since it shares that app's grants.

Schema and docs: `ttl` is a lifetime from creation; image pins are refs you
write in `tailworks.jsonc`, not something `tw deploy` writes; the
Cloudflare placement hints `host`, `hostname` and `region` are marked
deprecated in the schema (they still work); an internal class needs only
`"node": false`.

#### mcp-logs-parity

The MCP server's `logs` tool takes `outcome` and `caller`, so it has every
`tw logs` record filter, and `audit` takes `human` like `tw audit --human`.
The MCP `kill` tool and the admin UI's kill form now cascade by default, like
`tw kill`: the object's sub-agents are killed with it, attributed to the
caller and the reason. Pass `cascade: false` (or untick the checkbox) to kill
only the object; the reaper then kills its sub-agents within seconds, as
before.

#### python-microvm

Python Workers run on the microVM tier. The guest image now carries the
pinned Pyodide bundles (about 53 MB more per image, in
`/usr/share/tailworks/pyodide`), so a Python Worker or Durable Object with
`"tier": "microvm"`, or a tenant whose default tier is microVM, runs in a
microVM instead of being refused with `tier_unavailable`. The pins moved to
`internal/pyodide/bundles.txt`, which hostd and the guest image build both
read. See docs/python.md.

Operator action: microVM hosts need this release's guest image
(`rootfs.ext4`), as with any release. An older image has no bundles, and a
Python deployment on it fails at start.

#### python-support-292

Python Workers (Pyodide) run on tailworks (#292): a wrangler project with
`main = "src/entry.py"` and the `python_workers` flag deploys with
`tw deploy` and runs under `tw dev`, with Python Durable Objects (storage,
RPC, WebSocket hibernation), KV, R2, D1, service bindings and pure-Python
packages vendored into `python_modules/` by pywrangler. The caller's
verified tailnet identity is in `request.cf`, as for JavaScript Workers. New
template: `tw init --template python`. Cloudflare's own Python examples are
in the compat suite and COMPAT.md. Not yet supported for Python: crons,
Queues, Workflows, static assets, containers and the microVM tier; Python
Durable Objects have no tailnet node of their own. See docs/python.md.

Operator action: the first Python deployment on a host fetches the pinned
Pyodide bundles (about 53 MB, digest-checked) into `<data-dir>/pyodide`
(`tw-hostd -pyodide-dir`). On a host without internet access, copy them
there first (docs/python.md#offline-hosts).

#### r2-gc-666-580

R2: a get no longer fails with `r2_blob_missing` when its key is overwritten while it reads (#666). An overwritten or deleted object's bytes are now deleted 10 minutes after the index stops naming them (`tw-hostd -r2-gc-grace`), not at once, so a get that looked up the old object still reads it.

R2 with the `fs` backend: each host now sweeps its own disk every hour (`-r2-sweep-every`, `-r2-sweep-min-age`) and deletes blobs older than an hour that no bucket's index names (#580): bytes left on a host a workload moved away from, the bytes of a deleted bucket, and blobs left by a crash. The sweep asks tw-mgmt through a new host route, `POST …/stores/r2/{name}/referenced`; against an older tw-mgmt it deletes nothing.

Operator action: upgrade tw-mgmt before (or with) the hosts for the sweep to run. Expect up to 10 minutes of overwritten objects' bytes in each host's R2 backend.

#### simplify-cli-flag-removals

Five flags that did nothing useful are gone:

- `tw notify set --events`: it only ever accepted its own default,
  `approval_requested`. Drop the flag. The API's `events` field and the
  `events` line in `tw notify` are unchanged; the flag comes back when a
  second event exists.
- `tw types --remote` and `tw types --tenant`: `tw types` now declares only
  the secret names in `.dev.vars`, `.dev.vars.example` and the wrangler
  config's `secrets.required`, so its output is the same on every machine
  and `--check` is reliable in CI. The secrets comment in
  `worker-configuration.d.ts` no longer mentions `--remote`, so run
  `tw types` once if you commit that file and it declares secrets.
- `tw init --keep-tags`: it only ever kept the Durable Object class tags
  (the workload tag was always renamed after the app). Use
  `--object-tags [<Class>=]<tag>`, or edit `tailnet.objects` in
  tailworks.jsonc.
- `tw docs ls --limit` and `tw docs show --limit`: `--limit` is a
  `tw docs search` flag only.
- `tw-hostd -default-tier`: it was not an isolation floor (a deployment's
  or tenant's tier overrode it, and mgmt placement never saw it). It is
  hidden from `-help` for this release: `-default-tier process` is ignored
  with a warning, and `-default-tier microvm` stops tw-hostd at startup
  rather than quietly running unlabelled deployments in the process tier.

Operator action: if a host's service unit passes `-default-tier microvm`,
run `tw tenant set <tenant> --tier microvm` (or set `"tier": "microvm"` in
each app's tailworks.jsonc) and remove the flag before upgrading. If you
used `tw types --remote`, run `tw types` and add any missing secret names
to `.dev.vars.example` (placeholder values only) or `secrets.required`;
`tw secret ls --json` lists a workload's secrets in mgmt.

#### simplify-data-verbs

The data commands (`tw d1`, `tw kv`, `tw queues`, `tw r2`, `tw secret`) are
more consistent:

- `ls` and `rm` are the documented verbs everywhere, including `tw d1 ls`,
  `tw d1 rm`, `tw d1 migrations ls`, `tw kv namespace ls|rm` and
  `tw kv key ls|rm`. wrangler's `list` and `delete` (and `remove`, `del`)
  still work, for these and for `tw tenant`, `tw host`, `tw release`,
  `tw telemetry`, `tw notify`, `tw image public`, `tw docs` and `tw agent`
  (so `tw docs list` and `tw agent rm` work now).
- `tw kv key …` finds the namespace by `--namespace` given its name or its
  binding in the app's `wrangler.jsonc`. In an app with one
  `kv_namespaces` entry, it needs no flag at all. `--binding` still works,
  as the same flag. With `--workload <other>`, `--namespace` is still
  required. `tw r2 <bucket>` and `tw d1 <db>` take a binding too; a store
  the app declares by that name wins over a binding of the same name.
- Each verb takes only its own flags: `tw kv key get --help` no longer
  lists `--ttl` or `--prefix`, and a flag of another verb
  (`tw kv key get k --ttl 60`) is now refused with `bad_request` instead of
  ignored, as wrangler does. `--yes` is only on the commands that ask
  first.
- Flags may come before the verb in all five commands:
  `tw secret --tenant x ls` and `tw queues --limit 5 messages q` used to
  fail.

Completion offers only the documented spelling, so `tw d1 li<TAB>` no
longer completes (`tw d1 list` still runs).

Operator action: none. The `api/openapi.yaml` change is description text
only (the commands it names).

#### simplify-kill-logs-audit

Three day-2 commands now do the useful thing with no flags.

- `tw kill <object>` kills the object and its sub-agents (it cascades by
  default). `--cascade` is still accepted; `--cascade=false` kills only the
  object, and the reaper kills its sub-agents within seconds, as before.
  The cascade is now recorded in the audit trail as your kill (with your
  `--reason`), not the reaper's. `tw kill` still does not ask for
  confirmation.
- `tw logs` with no workload shows your app: the app in the current
  directory, else the tenant's only deployed workload (previews and
  replicas count as their workload). With several workloads it fails
  `bad_request` and lists one `tw logs <workload>` per workload. It no
  longer prints `hostd.log`, and it now works the same way from a linked
  machine. With `--json`, `logs.line` events carry `component` only for
  `--component`.
- `tw audit` with no object or mode shows the tenant's newest 50 records
  (`-n` for more), oldest first, still verified. When older records exist
  it says so and points at `tw audit --all`; with `--json` the result has
  `"truncated": true`. An object, `--human`, `--trace` and `--all` still
  list every record.

Operator action: scripts that read the host daemon's log with a bare
`tw logs` must pass `--component hostd`.

#### simplify-ls

`tw ls` lists every live object: it asks mgmt for live objects only, so
killed objects no longer use up the listing and hide the newest ones. It
lists up to 5000 objects. If there are more, it prints `… and N more live
objects` and sets the new `truncated` field in `--json`. `--all` now only
adds killed objects and stopped deployments. Stopped deployments are no
longer listed without `--all`. `--limit N` still sets the cap (`0` means
no cap). The PARENT column shows the parent's ID when the parent is not
listed.

`tw ls <workload>` lists one workload with its previews and replicas. Each
preview has a line under it: `preview of <workload> (alias <alias>) · tw
promote <workload> <alias>`. A name with no deployment and no objects is
`unknown_workload`.

The MCP `ls` tool also asks for live objects only, unless `all` is set.

#### simplify-mcp-config

`tw mcp` on a terminal now prints how to register tailworks' MCP server
(the same as `tw mcp --config`) instead of waiting silently for JSON-RPC
on stdin; agents, which run it with stdin a pipe, still get the bridge.
`tw mcp --json` means `tw mcp --config --json`. `tw mcp --config` now
prints the command or config for every agent `tw agent setup` supports
(Claude Code, Codex, Gemini CLI, Cursor, OpenCode), the ones installed
first, and its JSON gains an `agents` list and more `commands` keys (the
Claude Code command is now `claude mcp add -s user tw -- tw mcp`).
`tw agent setup` and `tw agent ls` end with a pointer to it.

#### simplify-status-verdict

`tw status` now leads with the verdict: `tw status · healthy · <state dir> ·
tailnet <tailnet>`. The mint mode and transport moved out of the header
(they are still in `--json` and `tw doctor`). The mgmt line shows the mint
queue, pending device deletes and warm keys in custody only when they are
not zero. The host line counts objects (`3 objects`) and breaks them down
only when some aren't ready (`3 objects (2 ready, 1 pending)`). The Worker
internet line is printed only when it warns or the path isn't `direct`. On
a linked machine, `tw status` counts each tenant's deployments and lists
only the ones with an error or not active; `tw ls` lists them all, and now
shows each deployment's pinned container images.

`tw up` and `tw status` now say, every time, which `tw up` flags tw.json
keeps for every later `tw up` and `tw upgrade` restart. The unsafe ones
(`--insecure-shared-host`, `--allow-experimental-flags`, `--local-dev`) go
on a `! unsafe` line, `--ephemeral` and `--allow-sibling-egress` on a
`› saved` line. `tw status` also flags a running host whose
`--insecure-shared-host` differs from tw.json.

`--json`: `tw up` and `tw status` (on the host) have a new `unsafeFlags`
list (`[]` when none). On a linked machine, `tw status --json` now has
`stateDir` and matches `$defs/status`, which documents both field sets
(`linked` tells them apart).

#### tailnet-https-360

A workload can now be served over HTTPS on the tailnet: set
`"tailnet": {"https": true}` in tailworks.jsonc and the workload node also
listens on `https://<name>.<tailnet>.ts.net` (port 443) with its own ts.net
certificate. A request that arrives that way reaches the Worker with an
`https://` `request.url` and `X-Forwarded-Proto: https` (a Node-tier app
gets the header), so code that insists on an HTTPS origin runs unmodified:
`@cloudflare/workers-oauth-provider`'s resource URL, `Secure` cookies,
OAuth redirect URIs (#360). `http://` on port 80 keeps working, unchanged
and not redirected; `tw deploy` prints the `https://` URL. For such an app
the caller grant that `tw deploy` and `tw policy` print, and that
`--apply-policy` / `tw policy --apply` write for a new app, covers
`tcp:443` as well as `tcp:80`. Apps without the setting keep `tcp:80` only.

The tailnet needs HTTPS certificates (and MagicDNS). Without them the
deploy fails with `tailnet_https_unavailable` and the active deployment
keeps serving. Headscale issues no ts.net certificates. Only the workload
node gets the listener: objects' own nodes and Tailscale Service names stay
`http://`. `tw dev` serves its local `http://` URL only and says so.

**Behaviour change for public routes:** a request on a public (Funnel)
route now has an `https://` `request.url`, the URL the client called, as
on Cloudflare. It used to be `http://<name>.<tailnet>.ts.net/…` with
`X-Forwarded-Proto: https`. Code that compared `request.url` with an
`https://` origin now matches without a workaround; code that rebuilt the
URL from `X-Forwarded-Proto` keeps working. Code that expected `http://`
in a public request's URL (string-building redirects or callback URLs
from it, say) now sees `https://`.

Operator action: a bundle with `tailnet.https` is placed only on hosts that
offer the `tailnet-https` feature; upgrade the hosts first. If an app's
caller grant was written before you turned `tailnet.https` on, or you wrote
it yourself, add `"tcp:443"` to its `ip`.

#### uninstall-one-path

`tw uninstall` removes tailworks from a machine in one command, where it
used to take five. It kills every object and deletes its device,
deregisters this host (separate-host layout), stops tailworks and removes
its login service, deletes mgmt's own node with the tenant's credential,
removes tailworks' skills from the coding agents it finds, removes the
install (or prints `npm uninstall -g tailworks`) and deletes the state dir,
`backups/` included. `--keep-state` keeps the state dir's data, and on a
linked developer machine it removes `link.json`, `cli/` and the install.
It prints what it will do and delete and asks first (`--yes` without a
terminal, `--dry-run` to only look). It refuses while the microVM tier's
helper is installed, while mgmt isn't healthy (`--force` skips the purge)
and while other hosts are registered. New error code: `uninstall_blocked`.
`install.sh --uninstall --purge` now removes the whole prefix, so both
ways end in the same place.

`get.sh` and `install.sh` refuse to install another version over a
running tailworks (no backup, health check or rollback that way) and name
the `tw upgrade` command instead. A same-version re-run (a repair) still
goes ahead; `--force` (`TW_INSTALL_FORCE=1` for `get.sh`) swaps anyway.

Operator action: a script that re-ran `get.sh` or `install.sh` over a live
install to upgrade it now fails: use `tw upgrade`, or `tw down` first, or
pass `--force` / `TW_INSTALL_FORCE=1`.

#### unlisted-do-plain

A Durable Object class that `tailworks.jsonc` leaves out of `tailnet.objects` is now internal (`"node": false`): a plain Durable Object, as on Cloudflare, with `idFromName`, `get(id)` and `newUniqueId`, and its storage under `<Class>`. This is what a project with only a wrangler config already got; before, any `tailworks.jsonc` (even one with only `tailnet.tags`) turned every unlisted class into a facet with no node, its storage under `Host_<Class>`. `tw` applies the default when it packs the app, so an app deployed by an older `tw` keeps running as it was until you redeploy it. `tw deploy` now says that such classes share the workload node. The `mcp` template no longer lists `TwBudget`. An unlisted class's `ctx.tailnet.connect()` now needs the class listed. With no node, an unlisted class needs no create admission, so Agents SDK apps that reach their agents through the imported `env` (Cloudflare's `cross-domain` and `mcp-elicitation` examples) now run unchanged.

Operator action: before redeploying an app with an unlisted class whose objects store data, list the class in `tailnet.objects` with `tags` to keep it in facet mode and keep its `Host_<Class>` storage; otherwise its objects start empty.

#### up-flags-preflight

`tw up --warm-keys`, `--pool-nodes` and `--port-mapping` now take effect in
the default single-process layout. Before, they were saved to `tw.json` but
only `--separate-host` read them, so a saved `--warm-keys 0`,
`--pool-nodes 0` or `--port-mapping` was silently ignored. With port
mapping off (the default), mgmt's own node now also skips the port-mapping
probe (#457).

`tw up --heartbeat`, `--kill-tombstone`, `--device-delete-delay` and
`--push-port` are deprecated. They still parse but are ignored (tw up says
so), and will be removed in a later release. The host uses a 1s heartbeat,
a 12s kill tombstone and an 8s device delete delay; values an older tw
saved in `tw.json` are still used. `--push-port` never worked with a
non-default port: the tailnet policy grants only port 7474 (#457).

`tw up` now checks that workerd runs (`workerd --version`) before it mints
mgmt's node key, and fails with `workerd_broken` and `tw doctor`'s fix
when it does not. On Linux without Landlock it prints the
"NO PROCESS SANDBOX" warning before it starts (#480).

Operator action: if you saved `--warm-keys 0`, `--pool-nodes 0` or
`--port-mapping` in the default layout, they now apply on the next start.

#### upgrade-fleet-rollback-486

`tw upgrade` has one job per subcommand now, and a rollback command.

- `tw upgrade [<version>]` upgrades this machine, with the flags that
  matter there (`--from`, `--plan`, `--yes`, `--allow-unsigned`;
  `--prefix`, `--health-timeout` and `--no-rollback` under Advanced). On a
  linked machine it still upgrades the fleet, and refuses the local-only
  flags with `bad_request` naming `tw upgrade fleet`.
- `tw upgrade fleet [<version>]` plans and runs a fleet upgrade (`--hosts`,
  `--canary`, `--soak`, `--settle`, `--no-wait`), and `tw upgrade fleet
  status|pause|resume|abort [<run-id>]` controls the run.
- `tw upgrade import` and `tw upgrade releases` replace `release import`
  and `release ls`. `tw upgrade import <version>` downloads the release's
  `SHA256SUMS`, checks `SHA256SUMS.sig` against the pinned release keys
  (always), downloads the tarball for each platform the self-upgrading
  hosts run (`--platform` names them instead), and imports it. Nothing
  fetches a release implicitly.
- `tw upgrade rollback [<backup-dir>] [--restore]` puts the release
  `install.sh` kept as `.prev` back, with tailworks stopped, restarted and
  health-checked. It restores the store too (the newest backup `tw upgrade`
  took of the previous release, then the restore fence) when the previous
  tw-mgmt can't open the store, or with `--restore`; then it asks you to
  type `rollback`. It keeps the current state in
  `<state>/backups/<time>-before-rollback` first. It replaces the five-step
  "roll back by hand" sequence, and every error and doc that printed it.

**Breaking:** the old spellings (`--fleet`, `status|pause|resume|abort`
straight after `tw upgrade`, and the `release` command) still work for this
release, hidden, and print the new spelling on stderr; they go away in the
next one. In `schema/cli.schema.json`, `$defs/release ls` is now
`$defs/upgrade releases`, `$defs/release import` is `$defs/upgrade import`,
and `$defs/upgrade rollback` is new.

Operator action: in scripts, replace `tw upgrade --fleet` with `tw upgrade
fleet`, `tw upgrade status|pause|resume|abort` with `tw upgrade fleet
status|pause|resume|abort`, and the `release ls|import` command with
`tw upgrade releases|import`.

#### workerd-1.20261208

The pinned workerd moves from 1.20261121.1 to 1.20261208.1, which carries
V8 15.9.128.39 (Chrome 159). The old pin's V8 15.8 was a milestone behind
Chrome stable (159.0.8154.58, 2026-12-08), so this picks up the V8 security
fixes Chrome 159 shipped (#702).

Other workerd changes apps may notice: WebSocket `send()` throws
`InvalidStateError` while connecting and sends a `Blob` as a binary message
(cloudflare/workerd#8845, #8850); `node:http`'s `statusMessage` defaults to
the status code's reason phrase (#8764); `console.count()` and
`console.time()` convert labels to strings (#8843); SubtleCrypto rejects
`SharedArrayBuffer`-backed views (#8775); `node:util` gains
`MIMEType.parse()` (#8108). `rpc_dispose_cancels_call` is no longer
experimental, and `internal_new_http_client` is a new experimental flag that
tailworks refuses like the others. Apps don't need changes.

On Linux, the process-tier sandbox now lets workerd read
`/sys/devices/system/node`: workerd's allocator reads the NUMA topology at
startup since cloudflare/workerd#8650 and aborts when Landlock refuses it.

Python Workers on the current compatibility dates now load Pyodide bundle
`pyodide_314.0.6_2026-08-17_13` (was `_12`). Hosts fetch it on first use,
and the microVM guest image carries it.

Operator action: workerd moves to 1.20261208.1.

### Features

#### add-cloudflare-chat-agent-pi-examples

Two new templates follow Cloudflare's Agents examples:
`tw init <dir> --template chat-agent` is the
[chat agent](https://developers.cloudflare.com/agents/examples/chat-agent/)
(`AIChatAgent` with a server tool, a browser tool and an approval tool),
and `--template pi-agent` is the
[Pi harness](https://developers.cloudflare.com/agents/harnesses/pi/)
(`PiHarness`: Pi Durable in a Durable Object). Each runs one agent per
caller on its own node. `chat-agent` serves a chat page at `/`. `tw init
--list` shows both.

Neither needs Workers AI: set `vars.LLM_URL` to
`http://<aperture-hostname>/v1` to use Aperture (or any OpenAI-compatible
gateway on your tailnet), and Aperture sees each chat or assistant as its
own node, with no API key in the app. With `LLM_URL` empty they use a
scripted model, so they run with no keys.

The Cloudflare Agents SDK (`agents`) is now 0.34.0 (was 0.33.0), which Pi
needs. The `agent`, `mcp` and `refund-approval` templates pin it too; an
app made from them keeps its own pin until you change it.

#### admin-ui-enums-filters

`GET /v1/objects` takes `tag` (the full `tag:<name>`, matched exactly) and
`human` (the exact `actingFor`, as on `GET /v1/audit`), and `GET /v1/audit`
takes `workload`: records whose object belongs to the workload, and mgmt
records that name it in their detail (deploy, undeploy, secrets). The admin
UI's objects and audit pages pass these filters to the API instead of
filtering client-side, so the audit page no longer shows an empty page that
"hid N records", and the objects page's acting-for filter is now an exact
login instead of a substring. The objects page's status choices and the
audit page's event suggestions now come from the API spec, so they list
every object state and audit kind (`assigned`, `transferred`, and the 50-odd
audit kinds the UI was missing).

A new store table, `audit_workloads`, holds each audit record's workload
(the hashed records are unchanged); the migration fills it for existing
records. Records written by an older tw-mgmt replica during a rolling
upgrade have no workload entry, so `?workload=` doesn't find them.

#### api-audience-r2-list

`GET /v1/tenants/{id}/workloads/{workload}/stores/r2/{name}/objects`
lists an R2 bucket's live objects (`admin|tenant:data`, paged with
`limit`/`cursor`, filtered by `prefix`). mgmt folds the bucket's index
itself, so `tw r2 object ls` no longer pages the raw journal. An index
entry written by a newer tailworks is `409 version_skew`.

The API contract (`docs/contracts/mgmt-api.md`) now has two route tables:
the operator API, and the host protocol (the routes only `tw-hostd`
calls). Role strings in `api/openapi.yaml` are in one order
(`admin|host|…`); what each role may call is unchanged.

Operator action: upgrade tw-mgmt before (or with) the CLI. `tw r2 object
ls` against an older tw-mgmt fails with `not_found` and says to upgrade
mgmt.

#### arm64-sandbox-source

An image alias can name a `source`: a digest-pinned published image that
fills the alias target when it isn't in tailworks' registry yet. On an arm64
deploy of `cloudflare/sandbox:<v>`, tw-mgmt then copies the rebuild into
`public/` itself (verified against the digest, once for every tenant), and
`tw deploy` builds a Dockerfile that names it from the same image.
`GET /v1/images/aliases` returns the new optional `source` field, and
`tw-mgmt -image-aliases` files accept it (a `source` must be pinned by
digest). The default aliases have no `source` yet: until tailworks' arm64
rebuilds are published, operators still build them and push them with
`tw image push`, and the `image_unavailable` and `mirror_disabled` errors
and docs/containers.md now say so.

#### audit-hide-plumbing-406

`tw audit` hides plumbing records by default: keys, credentials and
configuration released to a host (`credential`, `secret_release`,
`telemetry_release`, `volume_key`, `obo_root`, `remint`, `revoke`), pool
and container bookkeeping (`transfer`, `container_reserve`,
`container_release`, `image_pin`) and upgrade and purge steps
(`upgrade_step`, `release_artifact`, `tenant_purge_host`). The footer says
how many it hid, by kind; `-n` counts only the records shown. `--all`
(alone, or with an object, `--human` or `--trace`) or the new
`--kind <kind>` shows them. `tw audit --json` is unchanged and has every
record, as do `GET /v1/audit` and the audit log itself. The admin
console's audit page hides the same kinds without an event filter and
links to the page with them. `tw audit --trace <id> --all` now lists the
trace (it listed the whole tenant).

#### audit-who-did-what

The audit trail leads with who did what. `tw audit`'s one-line help is
"who did what, when and why", and its footer is a quiet
`N records · chain verified` when every chain verifies (per-chain detail
appears only for a failure or a retention-pruned chain; a failure still
prints `chain NOT VERIFIED: …` and exits `audit_unverified`). Scripts that
matched `chain verified: N records` should match `chain verified` or use
`tw audit --json` (`verified`). The admin console shows the audit chain
on the overview and object pages only when it fails verification, and the
audit page's integrity card sits below the records unless a chain fails,
when it moves to the top. `GET /v1/audit/verification` and the
`audit_unverified` error code are unchanged.

#### cli-help-subcommands

`tw <command> --help` for a command with subcommands (`tenant`, `host`,
`d1`, `kv`, `queues`, `r2`, `secret`, `docs`, `agent`, `image`,
`telemetry`, `notify`, `upgrade`, `release`, `custody`, `expose`) lists
each subcommand's usage on its own line instead of one long line, and
says `tw <command> <subcommand> --help` shows its flags; `tw help --all`
does the same. `tw tenant --help` no longer spells out every
`tenant set` flag (`tw tenant set --help` and docs/limits.md list them),
and `host`, `image` and `upgrade` show `[flags]` in their usage lines.
Running such a command without a subcommand names them all, from the
same list. docs/cli.md links a subcommand whose flags are the same as an
earlier section's ("Same flags as tw d1") instead of repeating the block,
which takes about 670 lines out of it.

#### containers-build-ctx

Containers: `tw deploy` honours wrangler's `image_build_context` and `image_vars` (and `build_context`/`build_vars` on a named image): the build context, and `--build-arg`s (their values are not echoed). Before, the context was always the Dockerfile's directory and the vars were dropped silently. Other `containers` keys tailworks ignores (`rollout_*`, `constraints`, …) now get one warning line each. `tw doctor` has a `containers` row saying whether this host offers containers and, if not, why; `tw up`'s tier line says `, containers` or `; containers off: see tw doctor`; `tw deploy`'s `no_host` (no host to build images for) lists the live hosts and their tiers instead of suggesting `tw host setup --microvm`; and `tw deploy` checks `docker buildx version` before building.

#### d1-execute-stdin-523

`tw d1 execute <db>` reads the SQL from stdin when neither `--command` nor
`--file` is given and stdin is not a terminal, as `tw kv key put`,
`tw queues send` and `tw secret put` do: `tw d1 execute notes-db < backup.sql`,
or `tw d1 export a | tw d1 execute b` to copy a database. Stdin holds at
most 8 MiB, the limit of one execute. `--command` and `--file` work as
before; giving both is still refused, and on a terminal with neither the
error now names the stdin form.

#### deploy-image-pins

`tw deploy` prints one `✓ image` line per container image it did not build, showing what mgmt pinned the ref to (`<Class> <ref> linux/<arch> → <repository>@<digest>`, plus the alias, public base or upstream digest it resolved through). `tw deploy --json` lists every pin in the result's `images` and on the `ready` event.

#### dev-port-473

`tw dev` honours the wrangler config's `dev.port`, as `wrangler dev`
does (#473). The port is `--port`, else `dev.port`, else 8787. A port you
chose fails when it is busy; when you chose none and 8787 is busy,
`tw dev` takes a free port and prints one line naming both. `dev.ip`,
`dev.local_protocol` and `dev.host` stay ignored: `tw dev` serves plain
HTTP on 127.0.0.1 only. The busy-port error now also suggests
`tw dev --port 0`.

#### dev-types-refresh-474

`tw dev` keeps a `tw types`-generated `worker-configuration.d.ts` current
(#474): on start and on each reload it rewrites the file when the config
has changed, so a new binding shows up in the editor without rerunning
`tw types`. It never creates the file and leaves hand-written files
alone, as well as files typed for an `--env`.
`tw types --check` stays the CI step.

#### do-cluster-hostd

Experimental, opt-in: replicate Durable Object storage (classes, D1, KV,
Workflows) to an S3-compatible bucket you bring, with `tw up --do-bucket
s3://bucket/prefix --do-bucket-credentials <file>` (tw-hostd `-do-bucket`).
Every commit is in the bucket before it is acknowledged, and objects follow a
workload to another host. The bucket's credentials stay in the host agent:
workerd reaches the bucket through a per-workload loopback proxy that keeps it
inside its own prefix. `tw status` and `GET /v1/deployments/{id}`
(`doReplication`) report each workload as `replicated`, `local` (and why) or
`bucket_unreachable`. A bucket outage stops the whole workload, stateless
Worker included, until the bucket answers (docs/do-replication.md). Without a
bucket nothing changes.

Operator action: none. A host's heartbeat gains an optional field that older
mgmt ignores; mgmt adds the `deployment_do_replication` table.

#### expose-names-521

`tw expose names` lists the public names a tenant owns, and
`tw expose release <name>` gives one up once nothing serves it, so any
tenant on the tailnet can deploy public routes under it next. They call
the existing `GET`/`DELETE /v1/tenants/{id}/public-names` routes, which
until now only a raw API call reached; the release is audited with the
operator as the actor. A release of a team tenant's (prefixed) public name
is now refused while its workload still serves public routes, as an
unprefixed one already was.

#### feat-321-node-budget

tailworks now says how many tailnet nodes an app uses. `tw policy` and
`tw deploy`'s preflight print an estimate line (for example "1 workload
node + 1 node per Room object") with the tenant's live node count;
`tw ls` has a `NODES` line and `tw doctor` a `node_budget` check. All of
them warn when the tenant's nodes are within 80% of its `maxObjects` or of
its hosts' node capacity (`tw-hostd -capacity-nodes`). With `--json`,
`tw policy`, `tw deploy` and `tw ls` carry the same numbers in a new
`nodes` field.

Every node is a device on your tailnet, so your Tailscale plan's device
limit applies. docs/limits.md has a new "Tailnet node budget" section with
the counting rule, and docs/recipes.md says when to give a Durable Object
class its own node and when to set `"node": false`.

#### fix-338-v8-patch-gap

tailworks now watches V8, not only workerd (#338). V8 security fixes arrive
as V8 rolls inside ordinary workerd releases, and the public signal is
Chrome's stable-channel release notes. A nightly job (`make v8-check`)
compares the V8 in the pinned workerd with the V8 in Chrome's stable channel
and opens a `security` issue when the pin is behind; `docs/RELEASING.md`
names that feed, the 7-day target for a High V8 CVE and which V8 a release
carries, and `docs/security-model.md` records that the shipped workerd
builds have no V8 sandbox.

For operators: `tw doctor` has a new `workerd_age` check that shows how old
the pinned workerd is and warns when it is more than 30 days old. The
once-a-day update notice and `tw version --check` now say "security
release, upgrade soon" when the latest release's notes have a Security
section; `tw version --check --json` has `securityRelease` for it.

#### headscale-autogroup-member

On Headscale, `tw deploy --apply-policy` and `tw policy --apply` now write
the caller grant for a new app (`autogroup:member` to the app's own tag on
port 80), the same as on Tailscale, instead of printing it for you to add.
Headscale v0.27 and later accept `autogroup:member` as a grant source, and
tailworks requires v0.29. `autogroup:admin` and the other autogroups are
still left out of the Headscale profile.

#### help-flag-groups

`tw <command> --help` lists the everyday flags first and the rest under
headings: `tw up` groups its flags (Control plane, Store and custody,
Retention, Layout and identity, Isolation and egress, Tuning, Development
and testing), and `tw deploy`, `promote`, `rollback`, `dev`, `link` and
`ls` put the flags most runs don't need under "Advanced". `--state-dir`,
`--json` and `--tenant` are printed once, on a closing `global:` line,
instead of in every flag list, and usage lines no longer repeat
`[--tenant <tailnet>]`. A few test-harness flags (`tw up --tsapi-url
--local-dev --allow-sibling-egress`, `tw link --tsnet-dir`, `tw host setup
--firecracker --jailer`) are named on one "also accepted" line instead of
being described. Every flag is still accepted and still completes; nothing
was removed. `tw dev`'s usage line now shows `--once` and
`--test-scheduled`; `tw logs`' leads with `-n`, `-f`, `--errors` and
`--console`. Every `--yes` has the same wording.

#### host-join-file

A new host needs no flags: the join file `tw host add` writes now also
carries the host ID, mgmt's URL, the control URL and (Headscale)
key-tags-only, so on the new machine `tw-hostd -join-token-file
<id>.join.env` is the whole command. tw-hostd keeps those settings beside
the node state (`<data-dir>/tsnet/join.env`, 0600, no secrets) after the
join, so later starts and restarts need no flags either. Per setting, a
flag wins, then the join file, then the saved settings; the control URL
defaults to Tailscale's only for a node that hasn't joined yet (a node with
state and no known control URL still refuses to start). `tw-hostd join
--token-file` reads the same file. `tw host add` prints the one-command
runbook and a systemd hint.

The mgmt API's `POST /v1/hosts` answer has two new optional fields,
`mgmtURL` and `keyTagsOnly`, so the join file is right when `tw host add`
runs on a linked machine. `tw host add --json` keeps every field. A join
file from an older `tw host add` still works with the flags as before.

#### host-rm-force-offers

`tw host rm --drain` is now `tw host rm --force`. It kills the host's
objects and releases its leases, which loses whatever they kept on that
host, so it should not share a name with `tw host drain`, which moves
workloads off without losing data. `--drain` still works for now, marked
"deprecated: same as --force". The API is unchanged
(`DELETE /v1/hosts/{id}?drain=true`).

mgmt's `lease_held` message for a workload pinned away from a live host
now says to redeploy with `--replace` (or `tw host drain <id>`), and
suggests `tw host rm <id> --force` only for a host that is gone for good.
The `takeover_unconfirmed`, `host_identity_mismatch`, `exists` and
`host_holds_leases` hints say `--force` too. An older tw CLI that reads one
of these hints doesn't know `--force` yet: use `--drain` there.

`tw host ls` calls its `TIERS` column `OFFERS` (a host offers isolation
tiers and, if it can, containers: containers are not a tier), makes it wide
enough for `process,microvm,containers`, and adds an `ARCH` column. With
`--json` each host also has `arch` and `features`. `tw status`'s host line
and the admin UI say "offers" too. The docs call the Node.js runtime the
Node runtime rather than the Node tier.

#### init-starting-points

`tw init` now presents four starting points, `hello` (the default),
`agent`, `mcp` and `static-site`, in its help, `tw help` and the README.
The other templates (`ai-agent`, `refund-approval`, `lock`,
`node-workflow`, `python`) are demos, patterns and other runtimes; they
are listed by the new `tw init --list` (with `--json`: `{"templates":
[{name, purpose, needs, guide, starting_point}]}`) and linked from their
guides. Every template name is still accepted by `--template`.

After creating an app, `tw init` (and `npm create tailworks` without `tw`
installed, in its `npx tailworks` form) prints the same two next steps
for every template: `cd <dir> && tw dev` to try it here with no tailnet,
then `tw deploy --apply-policy`, which shows the policy lines it needs,
asks, writes them and deploys. `node-workflow` still runs `npm install`
first, and `ai-agent` still says its tools need the `mcp` template.

#### jsonc-default-tags

`tailworks.jsonc` `tailnet.tags` is now optional: when it's left out,
`tw deploy` and `tw dev` tag the workload node `tag:tw-wl-<workload>`, the
same default a project without a `tailworks.jsonc` already gets, so a
minimal `tailworks.jsonc` is `{}`. The default is written into the bundled
`tailworks.jsonc`, so mgmt checks it like a tag you wrote (syntax, reserved
tags, `tagOwners`). An explicit `"tags": []` is still an error. With
`--env`, an omitted `tags` follows the environment's workload name
(`tag:tw-wl-shop-staging`). The `hello`, `static-site` and `python`
templates no longer list the tag, `tw init --tags` adds the line when the
template has none, and the `ai-agent` template's workload tag is now
`tag:tw-wl-ai-agent` (was `tag:tw-wl-ai`), matching its name.

`tailnet.objects.<Class>.agent` is no longer read: it only filled the
"Agent" column of the mgmt UI's deployment page, which is gone, and the
`agent` field is dropped from the API's `ClassConfig` (mgmt ignores it if
an older `tw` still sends it). The schema still accepts the key, so
existing files keep deploying.

#### mcp-logs-parity

The MCP server's `logs` tool takes `outcome` and `caller`, so it has every
`tw logs` record filter, and `audit` takes `human` like `tw audit --human`.
The MCP `kill` tool and the admin UI's kill form now cascade by default, like
`tw kill`: the object's sub-agents are killed with it, attributed to the
caller and the reason. Pass `cascade: false` (or untick the checkbox) to kill
only the object; the reaper then kills its sub-agents within seconds, as
before.

#### policy-prompt-default

On a terminal, plain `tw up`, `tw deploy` and (for a Headscale tenant)
`tw tenant add` now offer to write the tailnet policy lines tailworks
needs (a Tailscale tenant's policy is still never written): they show the lines and
ask `[y/N]`, as `--apply-policy` does. They ask only when the control
plane would accept the write (an OAuth client with Policy File › Read is
never asked). "n" goes on as before: `tw up` prints the lines (and still
stops with `policy_missing_tag_owners` when `tag:tw` doesn't own
`tag:tw-mgmt`, or on Headscale), `tw deploy` fails with `acl_denied` and
the snippet. The write itself is unchanged (additive, validated, If-Match,
audited).

Without a terminal, with `--json`, or with a bare `--yes`, nothing asks and
nothing is written, as before: automation keeps `--apply-policy --yes`.
`--apply-policy=false` never asks and never writes. mgmt's policy plan
(`POST /v1/tenants/{id}/workloads/{workload}/policy?dryRun=true`) gains
`canWrite`; with an older mgmt, `tw deploy` doesn't ask.

#### policy-renderer

Every policy snippet tailworks prints for you to paste now has the same
shape and starts with the same line: `// merge into your policy: put each
entry inside the existing section of the same name (don't add a second
one)`. That covers `tw policy`, the `tw deploy` preflight (on the terminal
and in the `acl_denied` / `funnel_required` fix), and `tw up`. Before, only
`tw up` printed it, and a block pasted next to an existing `"tagOwners"` or
`"grants"` section left the policy unparseable. `tw deploy`'s failure fix
is now one block instead of one per section, and the public-ingress
`tagOwners` entry no longer shows up twice in it.

Grants are printed as `{ "src": […], "dst": […], "ip": […] }` everywhere,
the policy-apply diff and `tw up`'s diff included (they used to be
key-sorted and unspaced). On a Headscale tailnet, `tw host add`'s
`policy_missing_tag_owners` snippet now offers `"tag:tw-host": ["tag:tw"]`
instead of `autogroup:admin`, which Headscale rejects.

The mgmt API's deploy preflight (`PreflightResult`) has a new `snippet`
object: everything missing as one typed policy snippet. The existing
string fields are still there, rendered from it. `missing[]` entries also
have a new `ip` field. The policy-apply answer's `callerGrant` uses the
same `{ "src": …, "dst": …, "ip": … }` form. A newer `tw` reading an
older mgmt still falls back to the string fields.

#### py-rpc-430

Another workload can call a Python Worker's RPC methods over a service
binding (`await env.PY.highlight_code(...)`), on its `Default` or a named
`WorkerEntrypoint` class, as it calls a JavaScript `WorkerEntrypoint`'s.
`get_caller(self.ctx)` in the `python` template's `tailworks.py` names the
calling node. Cloudflare's `js-api-pygments` example now runs deployed.
A Python Worker's app can't have a module named `_tw_main.py` (tailworks
generates it).

#### python-cron-queues-assets

Python Workers can now use cron triggers (`scheduled()`), Queues (producer
bindings and a `queue()` consumer, with per-message `ack()`/`retry()`) and
static assets (`assets`, `env.ASSETS`), as JavaScript Workers do. Python
Workflows are still refused. See docs/python.md.

#### python-microvm

Python Workers run on the microVM tier. The guest image now carries the
pinned Pyodide bundles (about 53 MB more per image, in
`/usr/share/tailworks/pyodide`), so a Python Worker or Durable Object with
`"tier": "microvm"`, or a tenant whose default tier is microVM, runs in a
microVM instead of being refused with `tier_unavailable`. The pins moved to
`internal/pyodide/bundles.txt`, which hostd and the guest image build both
read. See docs/python.md.

Operator action: microVM hosts need this release's guest image
(`rootfs.ext4`), as with any release. An older image has no bundles, and a
Python deployment on it fails at start.

#### python-support-292

Python Workers (Pyodide) run on tailworks (#292): a wrangler project with
`main = "src/entry.py"` and the `python_workers` flag deploys with
`tw deploy` and runs under `tw dev`, with Python Durable Objects (storage,
RPC, WebSocket hibernation), KV, R2, D1, service bindings and pure-Python
packages vendored into `python_modules/` by pywrangler. The caller's
verified tailnet identity is in `request.cf`, as for JavaScript Workers. New
template: `tw init --template python`. Cloudflare's own Python examples are
in the compat suite and COMPAT.md. Not yet supported for Python: crons,
Queues, Workflows, static assets, containers and the microVM tier; Python
Durable Objects have no tailnet node of their own. See docs/python.md.

Operator action: the first Python deployment on a host fetches the pinned
Pyodide bundles (about 53 MB, digest-checked) into `<data-dir>/pyodide`
(`tw-hostd -pyodide-dir`). On a host without internet access, copy them
there first (docs/python.md#offline-hosts).

#### recipe-mcp-connector-324

An MCP server on tailworks can be used from hosted assistants (claude.ai,
ChatGPT and other connectors) while the rest of the app stays
tailnet-only. `@tailworks/mcp`'s `withTailnet` takes a `publicOAuth`
option (`resource`, `authorizationServers`, `verify`): it serves the OAuth
protected resource metadata, answers public requests without a valid
bearer token with a `401` challenge, and refuses tokens whose audience
isn't the configured resource. Tools see who called through the new
`requester()`, which returns `{kind: "public", subject, login, …}` for such
a request; `caller()` and `authorizeTool()` still throw `public_request`
on it, so tools written for tailnet grants stay closed to the internet.
`introspectionVerifier({ endpoint })` checks tokens with RFC 7662 token
introspection (tsidp's `/introspect`). The recipe, with tsidp as the
authorization server, is docs/mcp-public.md.

#### simplify-data-verbs

The data commands (`tw d1`, `tw kv`, `tw queues`, `tw r2`, `tw secret`) are
more consistent:

- `ls` and `rm` are the documented verbs everywhere, including `tw d1 ls`,
  `tw d1 rm`, `tw d1 migrations ls`, `tw kv namespace ls|rm` and
  `tw kv key ls|rm`. wrangler's `list` and `delete` (and `remove`, `del`)
  still work, for these and for `tw tenant`, `tw host`, `tw release`,
  `tw telemetry`, `tw notify`, `tw image public`, `tw docs` and `tw agent`
  (so `tw docs list` and `tw agent rm` work now).
- `tw kv key …` finds the namespace by `--namespace` given its name or its
  binding in the app's `wrangler.jsonc`. In an app with one
  `kv_namespaces` entry, it needs no flag at all. `--binding` still works,
  as the same flag. With `--workload <other>`, `--namespace` is still
  required. `tw r2 <bucket>` and `tw d1 <db>` take a binding too; a store
  the app declares by that name wins over a binding of the same name.
- Each verb takes only its own flags: `tw kv key get --help` no longer
  lists `--ttl` or `--prefix`, and a flag of another verb
  (`tw kv key get k --ttl 60`) is now refused with `bad_request` instead of
  ignored, as wrangler does. `--yes` is only on the commands that ask
  first.
- Flags may come before the verb in all five commands:
  `tw secret --tenant x ls` and `tw queues --limit 5 messages q` used to
  fail.

Completion offers only the documented spelling, so `tw d1 li<TAB>` no
longer completes (`tw d1 list` still runs).

Operator action: none. The `api/openapi.yaml` change is description text
only (the commands it names).

#### simplify-install-channel

`tw version --check`, `tw doctor` and `tw upgrade --plan` print the same
upgrade command, chosen by how this `tw` was installed: `tw upgrade` for an
`install.sh` prefix, `tw backup && tw down && npm install -g
tailworks@<version> && tw up` for a global npm install, `npx
tailworks@latest …` for npx, `git pull && make build` in a source checkout,
and the `get.sh` line otherwise. Before, `tw version --check` said
`tw upgrade` for a source checkout or a copied binary, where it then failed.
On an npm install, `tw upgrade --plan` now prints the npm command instead of
failing; `tw upgrade` itself still refuses with `npm_install`.

After a healthy upgrade, `tw upgrade` runs the new `tw` to refresh the agent
skills an older `tw agent setup` wrote in your home directory (only files
and blocks `tw` wrote; nothing new is created), lists that step in
`--plan`, and reports it as `agentSkills` in `--json`. Project-scope skills
still need `tw agent setup --scope project` re-run in the project.

#### simplify-ls

`tw ls` lists every live object: it asks mgmt for live objects only, so
killed objects no longer use up the listing and hide the newest ones. It
lists up to 5000 objects. If there are more, it prints `… and N more live
objects` and sets the new `truncated` field in `--json`. `--all` now only
adds killed objects and stopped deployments. Stopped deployments are no
longer listed without `--all`. `--limit N` still sets the cap (`0` means
no cap). The PARENT column shows the parent's ID when the parent is not
listed.

`tw ls <workload>` lists one workload with its previews and replicas. Each
preview has a line under it: `preview of <workload> (alias <alias>) · tw
promote <workload> <alias>`. A name with no deployment and no objects is
`unknown_workload`.

The MCP `ls` tool also asks for live objects only, unless `all` is set.

#### simplify-mcp-config

`tw mcp` on a terminal now prints how to register tailworks' MCP server
(the same as `tw mcp --config`) instead of waiting silently for JSON-RPC
on stdin; agents, which run it with stdin a pipe, still get the bridge.
`tw mcp --json` means `tw mcp --config --json`. `tw mcp --config` now
prints the command or config for every agent `tw agent setup` supports
(Claude Code, Codex, Gemini CLI, Cursor, OpenCode), the ones installed
first, and its JSON gains an `agents` list and more `commands` keys (the
Claude Code command is now `claude mcp add -s user tw -- tw mcp`).
`tw agent setup` and `tw agent ls` end with a pointer to it.

#### simplify-secret-bulk

`tw secret bulk [<file>]` sets several of a workload's secrets at once,
like `wrangler secret bulk`: from a dotenv file (`tw secret bulk
.dev.vars`) or a JSON object of strings, or from piped stdin. It checks
every name, size and the workload's total before setting anything, never
prints a value, and only adds and replaces (secrets not in the input are
kept). If one PUT fails it stops and names the secrets set, failed and not
attempted. `--json` returns those three lists (`$defs/"secret bulk"`).

`tw notify set` and `tw telemetry set` now list their own flags
(`--webhook`, `--otlp`, `--header`, …) only under `set`: `tw notify
--help`, `tw notify rm --help` and the telemetry equivalents no longer show
them, and passing one to another verb is the usual unknown-flag error.

#### simplify-status-verdict

`tw status` now leads with the verdict: `tw status · healthy · <state dir> ·
tailnet <tailnet>`. The mint mode and transport moved out of the header
(they are still in `--json` and `tw doctor`). The mgmt line shows the mint
queue, pending device deletes and warm keys in custody only when they are
not zero. The host line counts objects (`3 objects`) and breaks them down
only when some aren't ready (`3 objects (2 ready, 1 pending)`). The Worker
internet line is printed only when it warns or the path isn't `direct`. On
a linked machine, `tw status` counts each tenant's deployments and lists
only the ones with an error or not active; `tw ls` lists them all, and now
shows each deployment's pinned container images.

`tw up` and `tw status` now say, every time, which `tw up` flags tw.json
keeps for every later `tw up` and `tw upgrade` restart. The unsafe ones
(`--insecure-shared-host`, `--allow-experimental-flags`, `--local-dev`) go
on a `! unsafe` line, `--ephemeral` and `--allow-sibling-egress` on a
`› saved` line. `tw status` also flags a running host whose
`--insecure-shared-host` differs from tw.json.

`--json`: `tw up` and `tw status` (on the host) have a new `unsafeFlags`
list (`[]` when none). On a linked machine, `tw status --json` now has
`stateDir` and matches `$defs/status`, which documents both field sets
(`linked` tells them apart).

#### tailnet-https-360

A workload can now be served over HTTPS on the tailnet: set
`"tailnet": {"https": true}` in tailworks.jsonc and the workload node also
listens on `https://<name>.<tailnet>.ts.net` (port 443) with its own ts.net
certificate. A request that arrives that way reaches the Worker with an
`https://` `request.url` and `X-Forwarded-Proto: https` (a Node-tier app
gets the header), so code that insists on an HTTPS origin runs unmodified:
`@cloudflare/workers-oauth-provider`'s resource URL, `Secure` cookies,
OAuth redirect URIs (#360). `http://` on port 80 keeps working, unchanged
and not redirected; `tw deploy` prints the `https://` URL. For such an app
the caller grant that `tw deploy` and `tw policy` print, and that
`--apply-policy` / `tw policy --apply` write for a new app, covers
`tcp:443` as well as `tcp:80`. Apps without the setting keep `tcp:80` only.

The tailnet needs HTTPS certificates (and MagicDNS). Without them the
deploy fails with `tailnet_https_unavailable` and the active deployment
keeps serving. Headscale issues no ts.net certificates. Only the workload
node gets the listener: objects' own nodes and Tailscale Service names stay
`http://`. `tw dev` serves its local `http://` URL only and says so.

**Behaviour change for public routes:** a request on a public (Funnel)
route now has an `https://` `request.url`, the URL the client called, as
on Cloudflare. It used to be `http://<name>.<tailnet>.ts.net/…` with
`X-Forwarded-Proto: https`. Code that compared `request.url` with an
`https://` origin now matches without a workaround; code that rebuilt the
URL from `X-Forwarded-Proto` keeps working. Code that expected `http://`
in a public request's URL (string-building redirects or callback URLs
from it, say) now sees `https://`.

Operator action: a bundle with `tailnet.https` is placed only on hosts that
offer the `tailnet-https` feature; upgrade the hosts first. If an app's
caller grant was written before you turned `tailnet.https` on, or you wrote
it yourself, add `"tcp:443"` to its `ip`.

#### uninstall-one-path

`tw uninstall` removes tailworks from a machine in one command, where it
used to take five. It kills every object and deletes its device,
deregisters this host (separate-host layout), stops tailworks and removes
its login service, deletes mgmt's own node with the tenant's credential,
removes tailworks' skills from the coding agents it finds, removes the
install (or prints `npm uninstall -g tailworks`) and deletes the state dir,
`backups/` included. `--keep-state` keeps the state dir's data, and on a
linked developer machine it removes `link.json`, `cli/` and the install.
It prints what it will do and delete and asks first (`--yes` without a
terminal, `--dry-run` to only look). It refuses while the microVM tier's
helper is installed, while mgmt isn't healthy (`--force` skips the purge)
and while other hosts are registered. New error code: `uninstall_blocked`.
`install.sh --uninstall --purge` now removes the whole prefix, so both
ways end in the same place.

`get.sh` and `install.sh` refuse to install another version over a
running tailworks (no backup, health check or rollback that way) and name
the `tw upgrade` command instead. A same-version re-run (a repair) still
goes ahead; `--force` (`TW_INSTALL_FORCE=1` for `get.sh`) swaps anyway.

Operator action: a script that re-ran `get.sh` or `install.sh` over a live
install to upgrade it now fails: use `tw upgrade`, or `tw down` first, or
pass `--force` / `TW_INSTALL_FORCE=1`.

#### up-headscale-infer

`tw up` on Headscale no longer needs `--control=headscale`: `--api-key-file`
with a `--control-url` other than Tailscale's selects the Headscale profile,
and on the default state dir `tw up --control-url <server_url> --tailnet
<base_domain>` reads the API key from `~/.config/tailworks/headscale.env`
(or `$XDG_CONFIG_HOME/tailworks/headscale.env`) when it exists. `tw tenant
add` infers the profile the same way (no default key file there).
`--control=headscale` is still accepted, `--control=tailscale` still wins,
and `--api-key-file` with Tailscale's control URL is still
`mint_mode_removed`, now with a hint to add `--control-url` on Headscale.
A bare `tw up` keeps the OAuth path even when `headscale.env` exists.

#### wrangler-build-command

`tw deploy`, `tw dev` and `tw policy` run a wrangler config's custom build
(`"build": {"command": "…"}`) before the built-in esbuild bundles, as
wrangler does: in a shell, in `build.cwd`, with the project's
`node_modules/.bin` on `PATH`. They print `› build      <command>` and
stream its output on stderr; a failing build stops the deploy with
`build_command_failed`. `tw dev` runs it at start and again only when a
file under `build.watch_dir` (default `./src`) changes, so the build's own
output can't trigger a reload loop. Projects such as Cloudflare's
durable-chat and multiplayer-globe templates no longer need `--wrangler`.
A Pages project, a pre-built `no_bundle` Worker and a `runtime: "node"` app
don't run it; other `rules` / `no_bundle` configs still need `--wrangler`.

### Fixes

#### api-client-scope-518

Contributor-only change: the generated Go client in `hostd/mgmtapi/v1` now
covers only the 32 `/v1` operations tw-hostd and `tw logs` call, so it is
about 16,600 lines instead of 44,100. The wire contract is unchanged; only
the description text in `api/openapi.yaml` moved, so this has no effect on
upgrades, auth, audit or policy.

#### api-deprecate-object-cert

`GET /v1/objects/{id}/certificate` is deprecated. It returns the same node
certificate as `GET /v1/certificates/{stableNodeID}?tenant=`, which is now the
only route tailworks itself calls (the admin UI's object page switched to it;
hostd already used it). The deprecated route still works, and its responses
carry a `Deprecation` header and a `Link` to the replacement
(`rel="successor-version"`). It will be removed no earlier than two releases
from now, with a Breaking note.

Operator action: scripts that call `GET /v1/objects/{id}/certificate` should
read the object's `stableNodeID` and `tenantID` (`GET /v1/objects/{id}`) and
call `GET /v1/certificates/{stableNodeID}?tenant=<tenantID>` instead.

#### compat-playground-614

workerd now gets the host's raised open-file limit. Go restores the soft
limit it was started with in every child process, and under launchd (a
`tw up` on macOS) that is 256, so a Worker with many SQLite-backed Durable
Object classes, such as the Agents playground, ran out of file descriptors
and answered with 500s and 503s.

#### cron-last-600

Cron triggers no longer rerun a minute after a workload moves to a host
whose clock is behind the old host's, or whose clock steps back after the
move (#600). hostd now reports the last minute whose triggers it ran in
its heartbeat (`DeploymentReport.cronLast`), mgmt keeps the latest per
workload, and the workload's assignment on its new host carries it
(`Assignment.cronLast`). The new host runs no trigger for that minute or an
earlier one. A minute more than 15 minutes ahead of the clock is ignored,
on both sides.

A new store table, `workload_cron_last`, holds the minute. During a rolling
upgrade, an older hostd doesn't report it and an older tw-mgmt doesn't hand
it over; the workload then behaves as before.

#### data-appworkload-524

`tw d1`, `tw kv`, `tw r2` and `tw secret` without `--workload` take the
workload from the app in the current directory. When that app failed to
load (a `tailworks.jsonc` schema problem, a bad wrangler config), they said
"no app in the current directory"; they now print the app's own error, with
a `--workload` fix line to skip the app. With no app config at all the
message is unchanged.

#### deploy-ready-shared

`tw promote` and `tw rollback` now report `deploy_crashloop`, with the
host's detail lines and the `tw logs <workload>` hint, when the promoted or
rolled-back deployment starts and then keeps exiting. They used to wait out
`--wait` and report `identity_pending` with no cause. The three commands now
share one readiness loop, so they can't drift apart again.

#### do-storage-565-577

A Durable Object's storage doesn't move with its workload, and now a move
back doesn't bring an old copy back either. When a workload returns to a
host that ran it before (a move, a takeover, or a deploy elsewhere after an
undeploy, then back), that host discards its old copy of the workload's
Durable Object storage before it starts the workload, so the objects start
empty there as on any new host: Workflow instances, Agent state and lock
holders from before the move don't resume (#565). The approvals that were
still pending in that copy go with it, and `tw approvals` lists a pending
approval only from the host that holds its workload's lease now.

`tw undeploy` and then a deploy again on the same host (or a preview
deployed again by its alias where `tw promote` undeployed it) keeps the
storage, as before, and its Durable Objects now answer again with their
state. Before, each one answered `410 killed` until the workload landed on
another host (#577).

mgmt tracks where each lease's run on its host began (a store migration
adds two columns to `leases`) and sends it to hosts in their assignments
(`leaseSince`). Storage written before this release resumes once on a move
back (it has no record of when it was written); an older mgmt sends no
`leaseSince`, and hosts keep their storage as before.

#### doctor-probe-all-addrs

`tw doctor`'s `public_probe` tries every address public DNS returns for a
Funnel name, not only the first. On a machine without IPv6, the probe used
to fail with "network is unreachable" on the name's IPv6 address even
though the IPv4 one answered.

#### fix-354-email-stub-prebuilt

A pre-built Worker (a Cloudflare Vite plugin build, or any `no_bundle`
config) that imports `cloudflare:email` now starts (#354). Before, workerd
failed with `No such module "cloudflare-internal:email"`, because only the
built-in bundler stubbed the import. The generated workerd config now
provides the stub for every Worker, so importing `cloudflare:email` works
however the Worker was bundled, and constructing an `EmailMessage` still
throws "cloudflare:email is not supported on tailworks". Hosts pick this
up when a workload is next deployed or restarted.

#### fix-356-cjs-require-builtins

The built-in bundler now handles a CommonJS dependency that `require()`s a
Node builtin, such as `dotenv`'s `require("fs")` (#356). Before, the Worker
bundled and then failed to start with `Dynamic require of "node:fs" is not
supported`. With `nodejs_compat` (or `nodejs_compat_v2`), each such
`require()` now imports the builtin, as wrangler does, so `dotenv` and
similar packages work without `--wrangler`. Without the flag, the
`require()` throws, when it runs, an error naming the package and telling
you to add `nodejs_compat`. A guarded `require()` that never runs still
does no harm.

#### fix-359-agentworkflow-deployed

An Agents SDK `AgentWorkflow` started with `runWorkflow` now runs on a
deployed host when its Agent's class has no node of its own (#359). Before,
it stayed queued: nothing reached the Agent, while the same app worked under
`tw dev`.

A Durable Object class missing from `tailnet.objects` (for example, a
`tailworks.jsonc` with only `tailnet.tags`) gets no node on a deployed host,
because mgmt declares only the classes `tailnet.objects` lists. tw-hostd
still asked mgmt for a node for every such object, on every call to the
object, and refilled a node pool for the class each time. mgmt refused both
(`pool node not created ... declares namespace "_pool"`, logged once a
second). Since the object was never one tw-hostd knew, a Workflow, which
has no create ticket, was refused it as a public request would be. tw-hostd
now gives these classes no node and asks mgmt for nothing. They stay in
facet mode, so their storage is unchanged, and their `fetch()` and
`connect()` leave as the workload node. A Workflow may now reach objects of
any class with no node, including `"node": false` classes. For classes
with their own node it still reaches existing objects only. mgmt's refusal
of a pool node now names the class it was for.

#### fix-364-undeploy-redeploy

`tw undeploy <app>` followed by `tw deploy` of the same app works again
(#364). The redeploy used to fail with `bootstrap_failed: the workload
node for <app> is killed` until `tw down --purge`, which purges every
killed object of the tenant on the machine. Undeploy kills the
workload's objects, and the next deploy reused the same node identity.

Now a deploy of a workload that has no running deployment (its latest one
was undeployed) first forgets that workload's killed objects. The host
forgets their tombstones once the workload is no longer assigned to it.
Every name the workload had can then be created again, including names
killed with `tw kill`. Each release is audited as `purge`. While a
workload stays deployed (redeploys, rollbacks, moves), a killed name
stays killed, as before. If a deploy finds its workload node killed, the
error now says to undeploy the app and deploy it again.
`scripts/demo.sh --cleanup` no longer needs a new `DEMO_NAME` for the
next run.

#### fix-377-audit-purge

`tw audit` no longer reports a host's chain as broken after a clean restart
(#377). Every `tw-hostd` restart, including `tw down [--purge]` and `tw up`
on the same state directory, used to start the host's audit chain over at
an empty `prevHash`, so `tw audit` said `host:<id> BROKEN at N (prevHash
does not link to the previous record)` and exited non-zero although
nothing was lost or changed.

A host that shuts down cleanly with every audit record delivered now saves
the hash of its last record (`audit-head` in its data directory), and on
the next start continues its chain from it, if mgmt's stored head is that
same hash. `PUT /v1/hosts/{id}` answers the head in a new `auditHead`
field. In every other case the host starts a new segment as before, and
`tw audit` still reports it: after a crash or an unclean exit, when records
were still queued at shutdown, or when the chain at mgmt no longer ends
with the host's last record.

A chain that already shows a break from an earlier restart keeps showing
it; only restarts after the upgrade (of both mgmt and the host) continue
the chain.

#### fix-391-rpcpromise

A Durable Object can now reach another object with
`env.X.get(env.X.idFromName(name))`, as well as with
`env.X.getByName(name)` (#391). Before, inside an object that runs as a
facet (the default), `idFromName` returned a pending RPC result and
`get()` failed with `Could not serialize object of type "RpcPromise"`.
The Agents SDK's `getAgentByName` takes that path, so one agent calling
another (the Agents playground's multi-agent demo) failed. Such an id's
`toString()` is the object's name; `idFromString` and `newUniqueId`
inside an object now fail with `bad_request`, since tailworks objects are
addressed by name.

#### fix-395-ctx-abort

A Durable Object that calls `ctx.abort()` now gets a fresh instance on its
next request or alarm, with its storage and alarm intact, as on Cloudflare
and under `wrangler dev` (#395). Before, an object running in facet mode
(the default) never recovered: every later request failed with the abort
reason until the host restarted. Only the request that was running when
the object aborted fails. `tw kill` is unchanged: a killed object stays
dead.

#### fix-412-queue-claim-cancel

A queue message is no longer lost for a visibility timeout when tw-hostd
stops a consumer at the moment mgmt claims it (#412). This happens on a
stale heartbeat, a self-fence, a redeploy or a shutdown. Before, mgmt
counted an attempt for a batch nobody received. The batch came back only
after the visibility timeout (60 s by default) with a retry used up, so a
message with `max_retries: 1` could reach its dead-letter queue without
ever running. Now, if the pulling request is gone when the claim commits,
or its answer can't be written, mgmt hands the batch back at once without
counting the attempt. A fenced host still claims nothing (#140).

#### fix-431-stale-release

Queues: when a consumer's workload moves (`tw deploy --replace`, a
takeover, a revoke) while its old host holds a batch it hasn't run yet,
the old host's hand-back is now accepted. The batch is visible again at
once and keeps its attempt count. Before, mgmt refused the hand-back
(`lease_lost`), so the batch waited out the visibility timeout and came
back with an attempt it never ran. With a low `max_retries`, a message
could reach its dead-letter queue having run fewer times than allowed
(#431). Only a release is accepted from the older epoch. Acks, retries
and extends from a host that lost the lease are still refused.

#### fix-432-reap-workerd

hostd now reaps workerd and Node processes left running by a previous
hostd that crashed (SIGKILL, an OOM kill, a panic). Each of them runs in
a process group of its own, so it outlived the crash. A restarted hostd
then started new copies next to the old ones, which still held the
workloads' Durable Object storage open and ran their alarms. hostd
records the process groups it starts in `<data-dir>/children.json`, with
each process's start time so a reused PID is never killed. At startup it
kills any group still listed before it starts anything (#432). Hosts under
systemd were already covered by `KillMode=mixed`. This fixes `tw up` on
macOS (launchd), `tw up --separate-host` and `tw dev`.

#### fix-501-stall-fence

A host that was stopped (a paused VM, a frozen process) for longer than
the 45 s lease no longer acts for a workload another host has taken over.
hostd fenced stateful workloads only after a heartbeat *failed*, and a
stopped host never saw one fail: its first heartbeat on resume succeeded
and carried the revoke, and until that was handled its Durable Objects
kept making egress calls (seen 2.7 s and 4.8 s after the new copy's
first, #501). A workload with Durable Objects now refuses ingress and
egress (`upstream_unavailable`) whenever the last successful heartbeat was
sent more than `FenceAfter` (30 s) ago, and serves again only after a new
heartbeat succeeds, with its revoke applied first.

#### fix-561-approval-decide-once

An approval is now decided once (#561). Two decisions for the same
waiting approval that reached the host at about the same time (two
approvers, or one approver retrying a slow request) were both accepted:
both got `200`, both were delivered to the Workflow and both were audited
as `approval_decision`, even when one approved and the other rejected.
Now the first one wins and the other gets `409 approval_not_pending`
("is being decided"). If delivering the decision fails, the approval
stays waiting and can be decided again.

#### fix-562-noop-write

A storage write that changes nothing on the host's copy (an R2 or KV
delete of a key the copy doesn't have, an R2 put whose `onlyIf` fails,
a D1 `UPDATE` that matches no row) is now checked against tw-mgmt's
journal before it is acknowledged. A workload's replica whose copy was
behind could acknowledge a delete of a key another replica had just
written, and the key stayed (#562). While tw-mgmt is unreachable such a
write now fails like every other write, instead of being acknowledged
unchecked. It costs one journal read.

#### fix-567-stale-pool-nodes

Pool nodes no longer leak when a workload moves to another host (#567).
A pre-joined pool node lives on the host that warmed it. When the
workload's lease moved (`tw deploy --replace`, or `--force-takeover` after
a host was cut off or stalled), the old host's pool nodes stayed `ready` in
mgmt with no host to run them, and their devices stayed on the tailnet.
Each move left up to `--pool-nodes` devices per hot class behind. Now a
deploy that places the workload on a host kills the pool nodes another
host warmed for it, which deletes their devices.

#### fix-574-r2-lost-answer

An R2 put (or multipart part) that failed because tw-mgmt's answer to its
index write was lost (mgmt crashed or the connection dropped after the
write committed) no longer deletes its bytes. The index had the new
object, so the key read `r2_blob_missing` until it was overwritten
(#574). The bytes are now deleted only when the index write certainly
didn't happen; otherwise they stay, at worst as an orphan.

#### fix-587-reap-dead-vm-helpers

On Linux, a hostd that runs microVMs as root without the `tw-vmhelper`
service no longer leaves a crashed predecessor's VMs running (#587). Its
in-process helper names its VMs, network namespaces, jails and cgroups
after hostd's pid. After a crash (an OOM kill, a panic, SIGKILL), the
restarted hostd has a new pid and never cleaned up the old ones: every
Firecracker VM kept running, still running its object's code, and its
netns, jail and cgroup stayed behind. Now hostd removes the state of every
in-process helper whose hostd is gone when it starts, and its own when it
stops. Hosts set up with `sudo tw host setup --microvm` (the helper
service) were not affected.

#### fix-594-cron-last

A cron trigger no longer runs a minute twice when the host's wall clock
was stepped back and hostd restarted (#594). hostd remembered the last
minute it had run only in memory, so after a restart, a clock that had
been fast (and was corrected) or stepped back ran minutes that had already
run. hostd now keeps that minute per workload in `<data-dir>/cron-last.json`.
It ignores a stored minute more than 15 minutes ahead of its clock, so a
clock that was badly wrong and has been fixed doesn't hold triggers back.

#### fix-611-exec-stdout-lost

A container exec on a busy microVM could report exit 0 with its output
missing: when the guest was slow to read a short-lived process's stdout
or stderr, the post-exit read deadline dropped what the process had
already written. The guest now sends everything buffered before it stops
reading, so only output written after the exit (by a daemon the exec
left behind) is cut off, as before.

#### fix-issue-389

`tw up`'s tagOwners fix is now safe to paste (#389). A tailnet with an
OAuth client already has a `tagOwners` section, so the old fix, a whole
second `"tagOwners": {…}` block that also repeated `tag:tw`, made the policy
fail to parse. When tw could read the policy, it now lists only the entries
to put inside the existing section; a tag that is already there keeps its
owners and gains `tag:tw`. Every printed snippet starts with a comment
saying to merge each entry into the existing section.

On a tailnet whose policy still allows all traffic (the default allow-all
grant or ACL), `tw up --apply-policy` and `tw up`'s policy check no longer
want the host ⇄ mgmt network grants: only the tagOwners and the admin
console's app grant are added. If the allow-all is narrowed later, `tw up`
reports the network grants as missing.

#### hostd-api-doc

The host agent's API has a current contract,
`docs/contracts/hostd-api.md` (it replaces
the v0-era `hostd-additions.md`): one table of tw-hostd's routes with the
surface each is served on (local socket, the host's tailnet push port,
in-process), who calls it (mgmt or which `tw` command) and what it does.

Operator action: none. No route moved or changed; the `api/openapi.yaml`
change is description text only (it points at the new file).

#### image-cache-cap

The converted container image cache is now capped at 20 GiB by default
(`tw-hostd -container-image-cache-max-mib`, default 20480; `tw up` passes
the same value). It used to have no cap, so every redeploy of a changed
Dockerfile left another converted image on disk for good. Past the cap the
least recently used images that no running container uses are removed and
pulled again on their next start. The image a start has just converted is
held before the cache is trimmed, so it is never the one removed, even when
it alone is larger than the cap (#476).

Operator action: none. To keep the old behaviour, start `tw-hostd` with
`-container-image-cache-max-mib 0` (no cap).

#### init-naming-parity

`tw init` renames a template's tags in one pass, so a tag the rename itself
produced is never renamed again. Before, with some workload names, a class
could end up with the workload's tag or the reverse, depending on map order.
`npm create tailworks` without `tw` on PATH now lowercases `İ` the way `tw
init` does, so both give a directory such as `İstanbul_App` the workload
name `istanbul-app`.

#### jsonc-drifts

`tailworks.jsonc` fixes. `tailnet.egress.via: "exit-node"` is accepted by
`tw dev` and `tw deploy`: the schema refused it as an unknown key, though
hostd and mgmt already read it. A deploy with it still fails with
`feature_unavailable` until a host offers exit-node egress.

`public.limits`: an unset `burst` (`ipBurst`) now follows `rps` (`ipRps`):
two seconds' worth of the rate, never below the default (100, or 20 per
client IP) and never above the ceiling. A deployed workload with `rps`
above 50 (or `ipRps` above 10) and no burst gets a larger burst when its
mgmt is upgraded; nothing gets a smaller one.

The wrangler templates no longer repeat `name` in `tailworks.jsonc`: the
wrangler config's `name` names the workload. When both files set a name and
they differ, `tw deploy` and `tw dev` print a note saying which wins
(tailworks.jsonc, as before). They also note a workload tag
`tag:tw-wl-<other>` named after a different app, as a copied and renamed
app has, since it shares that app's grants.

Schema and docs: `ttl` is a lifetime from creation; image pins are refs you
write in `tailworks.jsonc`, not something `tw deploy` writes; the
Cloudflare placement hints `host`, `hostname` and `region` are marked
deprecated in the schema (they still work); an internal class needs only
`"node": false`.

#### policy-fix-texts

`tw deploy`'s `acl_denied` error now also says that tw can add the lines
itself: `tw deploy --apply-policy` (it shows them and asks first). When
the tenant's OAuth client can't write the policy, `tw deploy
--apply-policy` says so in one line and fails with `acl_denied` and the
snippet to paste, instead of `policy_write_denied`; with
`--allow-missing-grants` it deploys without the lines.

`tw upgrade` restarts `tw up` with `--apply-policy=false`, so an
unattended restart never touches the tailnet policy. `tw up --yes` is
documented as what it is: it skips the confirmation before
`--apply-policy` writes the policy.

#### python-small-items

docs/python.md no longer says only pure-Python packages work: packages
pywrangler vendors run, including Pyodide builds of packages with native code
(pydantic-core under FastAPI, Pillow). The compat suite now vendors the Python
examples' packages with `uv run pywrangler sync` and runs Django, FastAPI,
Flask, the Python MCP SDK, Pillow and requests/httpx examples. RPC into a
Python Worker over a service binding is documented as not supported yet (#430).

#### r2-gc-666-580

R2: a get no longer fails with `r2_blob_missing` when its key is overwritten while it reads (#666). An overwritten or deleted object's bytes are now deleted 10 minutes after the index stops naming them (`tw-hostd -r2-gc-grace`), not at once, so a get that looked up the old object still reads it.

R2 with the `fs` backend: each host now sweeps its own disk every hour (`-r2-sweep-every`, `-r2-sweep-min-age`) and deletes blobs older than an hour that no bucket's index names (#580): bytes left on a host a workload moved away from, the bytes of a deleted bucket, and blobs left by a crash. The sweep asks tw-mgmt through a new host route, `POST …/stores/r2/{name}/referenced`; against an older tw-mgmt it deletes nothing.

Operator action: upgrade tw-mgmt before (or with) the hosts for the sweep to run. Expect up to 10 minutes of overwritten objects' bytes in each host's R2 backend.

#### simplify-onboarding-hints

The first `tw up` on a terminal now shows how to create the OAuth client
before it asks for the secret: the `"tag:tw": ["autogroup:admin"]` line to
add, the Access controls and Trust credentials console URLs, and which
scopes to pick (scopes can't be changed on an existing client). Without a
terminal, `mint_mode_required` shows the same steps.

`tw host add`'s `policy_missing_tag_owners` snippet now names only the
missing `tag:tw-host` entry, as one line to put inside the existing
`tagOwners` section.

`tw custody migrate` no longer needs `--to setec` (setec is the only
target): `tw custody migrate --setec-url <url>`. `--to setec` is still
accepted. `tw up --custody setec` on a file-custody install prints the
exact migrate command, with its setec URL.

#### stores-read-deadline-38

KV, D1 and R2 reads no longer stall when mgmt is slow or unreachable
(#38). A read that wants fresher data than the host has waits at most 2 s
for mgmt, then answers from the host's copy; while mgmt stays unreachable,
later reads answer at once and the host retries in the background every
5 s. Concurrent catch-ups with mgmt share one request, and hostd gives up
on a journal read after 10 s instead of 30 s. Before, a slow or
black-holed mgmt could hold each D1 read for up to 30 s per queued
catch-up.

Writes are unchanged: they still fail while mgmt is unreachable (an
acknowledged write is always in mgmt's journal). The docs now say what
happens to reads during a mgmt outage: a workload with a Durable Object
class (not `"fence": "never"`) is stopped by its host after 30 s without
mgmt, stores included; only workloads without one keep serving reads.

#### up-flags-preflight

`tw up --warm-keys`, `--pool-nodes` and `--port-mapping` now take effect in
the default single-process layout. Before, they were saved to `tw.json` but
only `--separate-host` read them, so a saved `--warm-keys 0`,
`--pool-nodes 0` or `--port-mapping` was silently ignored. With port
mapping off (the default), mgmt's own node now also skips the port-mapping
probe (#457).

`tw up --heartbeat`, `--kill-tombstone`, `--device-delete-delay` and
`--push-port` are deprecated. They still parse but are ignored (tw up says
so), and will be removed in a later release. The host uses a 1s heartbeat,
a 12s kill tombstone and an 8s device delete delay; values an older tw
saved in `tw.json` are still used. `--push-port` never worked with a
non-default port: the tailnet policy grants only port 7474 (#457).

`tw up` now checks that workerd runs (`workerd --version`) before it mints
mgmt's node key, and fails with `workerd_broken` and `tw doctor`'s fix
when it does not. On Linux without Landlock it prints the
"NO PROCESS SANDBOX" warning before it starts (#480).

Operator action: if you saved `--warm-keys 0`, `--pool-nodes 0` or
`--port-mapping` in the default layout, they now apply on the next start.

## v0.5.0 (2026-11-24)

workerd 1.20261121.1.

### Upgrade actions

#### deps-workerd-1.20261121.1

The pinned workerd moves from 1.20261118.1 to 1.20261121.1. `fetch()` now
rejects with a `TypeError` when a response head doesn't parse
(cloudflare/workerd#8535), `Body.formData()` rejects with the body stream's
error (#8679), `new Request(request, init)` leaves the original body usable
when it throws (#8681), and `TextDecoder` keeps its state after a fatal
streaming error (#8658). In `node:net`, connect failures to unknown hosts carry
Node's `ENOTFOUND` properties (#8648) and IDN hosts are converted to ASCII
(#8709). Apps don't need changes.

Operator action: workerd moves to 1.20261121.1.

#### policy-define-connects-tags

`tw policy` is easier to act on:

- `tw policy --apply` and `tw deploy --apply-policy` now handle a
  `tailnet.connects` target that is another tailworks app's tag before that
  app is deployed (say `tag:tw-wl-mcp`). Before, the tag had no `tagOwners`
  entry, so tailworks left the grants to it for you to add, and the snippet
  `tw policy` printed was rejected by the control plane (a grant to an
  undefined tag). Now tailworks adds the tag's `tagOwners` entry (the one
  deploying that app would add) and writes the grants; the printed snippet
  includes it too. Tenants with their own owner tag (teams) still define
  such tags themselves: the tag may be another team's.
- `tw policy --apply` prints one report: the checks, what it will add, and
  after writing either "run tw deploy" or what is still missing. It no
  longer prints the whole report a second time or shows policy ETags.
- What tailworks won't write is listed once, as a short reason, and stays in
  the snippet to paste.
- An app whose workload and object tags both need the same grant gets one
  grant with both sources, not one per tag. `tw policy` also names which
  node carries each of the app's tags.

The preflight result has a new `undefinedConnects` field.

#### readme-simplify-quickstart-tw-up

`tw up` needs no flags on a new machine. With the default state dir it reads
the OAuth client from `~/.config/tailworks/oauth.env`, and on the first run
asks for the Client Secret and saves it there (0600). It installs the login
service by default (`--service=false` to skip it); an existing state dir keeps
how it runs, so `tw upgrade` doesn't change it. It no longer asks for
confirmation (`--yes` is accepted and does nothing), and it tightens an OAuth
client file other users can read to 0600 instead of refusing it.

The `hello` template no longer declares `tailnet.connects: ["tag:db"]`, a tag
most tailnets don't have (pasting its grant failed with `tag not found`).
`tw deploy` now ends with a `curl` line for the app and `tw logs <app> -f`.
The README is rewritten as a short quick start.

#### release-rehearsal-fixes-4

The `node-workflow` template now builds from an installed release. Before,
`tw dev` and `tw deploy` failed with `Cannot find package 'esbuild'`
because create-tailworks loaded esbuild from its own install directory,
which a release doesn't include. It now uses the app's own esbuild, and the
template lists esbuild as a dependency.

Operator action: in an app made from the `node-workflow` template with an
earlier release, run `npm install --save-dev esbuild@0.28.2`.

#### service-bindings-293

wrangler `services` (service bindings) work between workloads of one
tenant: `env.AUTH.fetch()` (streaming bodies, WebSocket upgrades) and JS RPC
to the target's default `WorkerEntrypoint` or a named `entrypoint`, with
structured-clone arguments and results. The call is a tailnet call from the
calling node (the workload, or the facet object), so the target's
`getCaller()` names it (`getCaller(this.ctx)` in an RPC method), and it
needs a grant from the caller's tags to the target's like any tailnet call.
`tw types` emits each binding as `Fetcher`, and `tw deploy` no longer warns
that `env.<binding>` will be undefined. Functions, `RpcTarget` stubs and
streams can't be RPC values (`rpc_not_forwardable`); a missing target is
`service_not_found`.

A tailnet call between objects or workloads on the **same host** now works
without `tw up --allow-sibling-egress`: netd delivers it in process to the
destination's ingress, after the same netmap and packet-filter checks a call
from another host gets (so `addMcpServer` to an MCP server on the same host,
and clients of the `lock` workload on its host, work). `--allow-sibling-egress`
now only makes those calls hairpin over WireGuard.

Operator action: mgmt gains `GET /v1/tenants/{id}/workloads/{workload}/service-bindings/{binding}`
(host role). A deployment with `services` is placed only on hosts that
advertise the `service-bindings` feature, so upgrade mgmt and hosts first.

#### static-assets-278

wrangler `assets` (static files) now work. `tw deploy` and `tw dev` read
`assets.directory` and ship its files with the Worker; the host serves them
with Cloudflare's semantics: `Content-Type`, `ETag` and `304 Not Modified`,
`html_handling`, `not_found_handling` (`single-page-application`,
`404-page`, `none`), `run_worker_first` (so the Worker can check
`getCaller(req)` before a file is served) and `env.ASSETS.fetch()`. `tw dev`
reloads when a file changes. `.assetsignore` is honoured, and `_redirects`
and `_headers` work with Cloudflare's syntax (`tw` rejects a bad line
before uploading). A config with `assets` and no `main` deploys as a site
with no Worker. The files
count against the 64 MiB bundle. `tw types` types the binding as `Fetcher`.
The `assets: not supported` warning is gone. Try it with
`tw init my-site --template static-site` (docs/wrangler.md#assets).

Operator action: upgrade hosts before deploying an app with `assets`. A
bundle with `assets` needs the new `assets` host feature, so mgmt places it
only on upgraded hosts.

#### tcp-egress-294

Workers and Durable Objects can open raw TCP sockets. Stock `connect()`
from `cloudflare:sockets` now works, so database and cache drivers built for
Workers (postgres.js, and others that use `connect()`) reach a server on your
tailnet. A socket gets the identity and policy of `fetch()`:

- From a facet-mode Durable Object it leaves as the object's own node.
- From the Worker and from plain-DO objects it leaves as the workload node.

The same refusals apply (`forbidden_destination`, `peer_not_visible`,
`internet_egress_unavailable` under `tailnet.egress.internet`). `tw kill`
resets an object's open sockets. Each flow is a trace span and an `egress`
audit record (bytes and duration), and each refusal is a `deny` record.

`ctx.tailnet.connect()` is built. It returns the same socket, and a refusal
rejects `opened` with a typed `TailnetError`. `{ tls: "netd" }` has the host
do TLS to the destination. In a plain-DO object it throws `not_supported`.
`tailnet.connects` entries can name a port (`"tag:db:5432"`), so `tw deploy`
checks and prints the grant for that port. Recipe:
docs/recipes.md#connect-to-postgres-on-your-tailnet. Design: ADR-052.

Not yet: `secureTransport: "on"` / `"starttls"` on stock `connect()`
(workerd can't hand a TLS socket to tailworks' egress). On the tailnet, turn
the driver's TLS off: WireGuard already encrypts the flow. Each object has at
most 256 open sockets (`socket_limit`).

Operator action: upgrade hosts before deploying apps that use `connect()`.
On an older host `connect()` still fails.

### Features

#### doctor-readable

`tw doctor` now prints a short summary instead of one long paragraph per
check. It starts with how many checks failed, warned, passed and were
skipped. Failures and warnings come next, each with its fix, and the
passing checks are folded into one line per group (Install, Tailnet,
Storage, Isolation, and Linux host on Linux). Long lines wrap to the
terminal width, and your home directory is shown as `~`. `tw doctor -v`
prints the full detail of every check, as before. `tw doctor --json` is
unchanged, except that each check now has a `group`.

In single-process mode, missing `tw-mgmt` and `tw-hostd` binaries are now
reported as info rather than a warning, because they aren't needed there.

#### fix-295-autoapprovers

`tw policy --apply` and `tw deploy --apply-policy` now write the
`autoApprovers.services` entry a workload with `tailnet.service` needs, so
you no longer paste it into the policy by hand. The entry is as narrow as
it gets: only the workload's own `svc:` name, approved only for the tags
its node is deployed with, and only `tag:tw*` tags (`policy.Check`
refuses anything else, and the merge never changes existing
`autoApprovers` entries, routes or exit nodes). On Headscale, or when the
workload's tag isn't defined in `tagOwners`, the entry stays in the
"add it yourself" list. The `api/openapi.yaml` change is to the
description of `POST /v1/tenants/{id}/workloads/{workload}/policy` only:
no field was added or removed.

#### fix-295-custody-setec

`tw custody migrate --to setec --setec-url <url>` moves an install that
started on file custody to setec, so it can run several mgmt replicas. Run
it with tailworks stopped. It maps every file custody entry back to its
name, and refuses (`custody_unmapped`) if any entry can't be named. To name
entries written before mgmt indexed custody names, it first backfills
`custody_names` from the store's rows and the audit trail. It copies every
entry, reads each one back from setec, backs up the state, and then
switches `tw.json` to setec custody. File custody is left as it was. See
`docs/postgres.md`, "Move file custody to setec".

#### fix-295-hostd-backup

`tw backup` now also copies each workload's Durable Object storage and,
with the `fs` backend, R2 object bytes, while tailworks runs. Before, you
had to `tw down` to back these up. Each object's SQLite database is copied
with `VACUUM INTO` through a read-only connection that shares workerd's
locks, so each copy is the object as of one committed write and workerd
keeps serving. R2 blobs are immutable, so they are copied (or hard-linked
on the same disk) before and after mgmt's store. `backup.json` has a new
`hostd` entry that lists the workloads and counts the databases and blobs.
`tw restore` puts them back and moves what it replaces into the safety
backup. `tw backup --hostd=false` copies the control plane only, as
before. microVM DO volumes, Node.js workloads' data directories and other
hosts' storage are still not included; `backup.json` says so.

#### fix-295-tracing

Traces now cover Durable Object RPC, alarms and cron runs. An RPC call
(`stub.method(...)`) gets a CLIENT span in the caller and a SERVER span in
the object, in the caller's trace. Each alarm and each cron run starts its
own trace, so their records in `tw logs --source requests` now carry a trace
ID. Egress, `ctx.tailnet.fetch()` and DO calls made inside them join that
trace. What is still not traced is listed in `docs/observability.md`.

#### fix-295-worker-internet

`tw up --worker-internet=off` turns off Workers' internet egress for the
whole host, as `tw-hostd -worker-internet=off` already could. The default
is `direct`: Workers' `fetch()` reaches public internet hosts through the
host's network, narrowed by each workload's `tailnet.egress.internet`. The
setting is saved in `tw.json`, so `tw down` / `tw up`, a service restart
and `tw upgrade` keep it; give the flag again to change it. `tw status`
shows it on a new `internet` line (and as `workerInternet` in
`tw status --json`), and `tw doctor` has a `worker_internet` check that
warns when the running host still runs a different setting than `tw.json`.

#### fix-301

Projects built with the Cloudflare Vite plugin (`@cloudflare/vite-plugin`:
React Router, the React and Workflows starters, Agents SDK examples) now
deploy with `npm run build && tw deploy`. Like `wrangler deploy`, `tw
deploy`, `tw dev`, `tw policy` and `tw types` follow
`.wrangler/deploy/config.json` to the config the build wrote, print one line
saying so, and keep `tailworks.jsonc` from the project directory. The
built-in bundler packs a pre-built `no_bundle` Worker (ES-module `rules` for
only `.js` / `.mjs`, as the Vite plugin writes) as it is, instead of failing
with `build_failed`; `--wrangler` is no longer needed for these projects
(docs/wrangler.md#vite).

#### implement-issue-240

The tw CLI is on npm (issue #240): `npx tailworks init hello && cd hello && npx tailworks dev`, or `npm install -g tailworks` for `tw` (and `tailworks`) on your PATH. The `tailworks` package is a small shim. npm installs it with one platform package, `@tailworks/cli-darwin-arm64`, `@tailworks/cli-linux-arm64` or `@tailworks/cli-linux-amd64`. Each is made from the signed release tarball and published with provenance: the same `tw`, daemons, workerd and bundler, without the microVM guest. State stays in `~/.tailworks`.

On an npm install, `tw upgrade` refuses with the new `npm_install` error and says to upgrade with npm (`tw down && npm install -g tailworks@latest && tw up`). `tw version --check` prints that command, and `tw-hostd -self-upgrade` refuses. `tw up` from `npx` runs without a login service, because npm can clear npx's cache, and `tw up --service` from there refuses. `tw doctor` has a new "installed by" check (install.sh, npm or npx), and on Linux its microVM check says the npm package has no guest. The README quick start now starts with npm. `scripts/get.sh` remains the way to install without Node.js, and the only one with the microVM tier.

#### init-existing-tags

`tw init` can now use tags your tailnet policy already has, instead of
naming new ones after the app. `--tags tag:tw-app` sets the workload
node's tags, and `--object-tags tag:tw-agent` sets the tags of every
Durable Object class with its own node (`--object-tags <Class>=tag:a` sets
one class). A new app then needs no policy change, which helps when someone
else manages the policy file. `tw init` checks the tags before it writes
anything, and refuses tailworks' own tags (`reserved_tag`).

#### pages-functions-issue-285

Cloudflare Pages projects deploy with `tw deploy` and run under `tw dev`.
A wrangler config with `pages_build_output_dir` (or no `main` plus a
`functions/` directory or a `_worker.js`) is a Pages project: the output
directory is served as static assets, and `tw` compiles `functions/` into
the Worker itself, with no wrangler needed. File-based routing
(`[param]`, `[[catchall]]`, nested directories), `onRequest` and
per-method handlers, `_middleware` chains, the full EventContext
(`params`, `data`, `next()`, `waitUntil`, `passThroughOnException`,
`functionPath`), `_routes.json` and advanced-mode `_worker.js` work as on
Cloudflare. `tw dev` reloads on an edit under `functions/`. `tw` warns
when `functions/` reads an `env.X` that the config doesn't declare (Pages
dashboard bindings aren't in git). See docs/wrangler.md#pages.

The bundle is an ordinary static-assets bundle, so hosts need the
`assets` feature (an earlier release) and nothing new.

#### readme-simplify-quickstart-tw-up

`tw up` needs no flags on a new machine. With the default state dir it reads
the OAuth client from `~/.config/tailworks/oauth.env`, and on the first run
asks for the Client Secret and saves it there (0600). It installs the login
service by default (`--service=false` to skip it); an existing state dir keeps
how it runs, so `tw upgrade` doesn't change it. It no longer asks for
confirmation (`--yes` is accepted and does nothing), and it tightens an OAuth
client file other users can read to 0600 instead of refusing it.

The `hello` template no longer declares `tailnet.connects: ["tag:db"]`, a tag
most tailnets don't have (pasting its grant failed with `tag not found`).
`tw deploy` now ends with a `curl` line for the app and `tw logs <app> -f`.
The README is rewritten as a short quick start.

#### require-exit-node-egress-hosts-workloads

A host can send every workload's internet egress through a tailnet exit
node: `tw up --worker-internet=exit-node=<node>` (or `tw-hostd
-worker-internet=exit-node=<node> -container-internet=exit-node`). The
host's own node (`tag:tw-host`) uses the exit node, so the destination
sees the exit node's address and the host's resolver never sees the names
(they resolve at the exit node, or at `dns=<ip>` through it). netd's SSRF
guard is unchanged. When the exit node is missing, not offered, offline or
refuses DNS, internet egress is refused with the new `exit_node_unavailable`
code; the host never falls back to its own network. `tw status` and
`tw doctor` show the exit node and why it is unusable.

A workload can require it with `tailnet.egress.via: "exit-node"` in
tailworks.jsonc. Such a deploy needs the new host feature
`internet-exit-node`, which a host advertises only when its path is an
exit node; mgmt places it only there (`feature_unavailable` otherwise).

Operator action: none unless you use it. To use it, grant `tag:tw-host` →
`autogroup:internet` in the tailnet policy and approve the exit node's
routes.

#### service-bindings-293

wrangler `services` (service bindings) work between workloads of one
tenant: `env.AUTH.fetch()` (streaming bodies, WebSocket upgrades) and JS RPC
to the target's default `WorkerEntrypoint` or a named `entrypoint`, with
structured-clone arguments and results. The call is a tailnet call from the
calling node (the workload, or the facet object), so the target's
`getCaller()` names it (`getCaller(this.ctx)` in an RPC method), and it
needs a grant from the caller's tags to the target's like any tailnet call.
`tw types` emits each binding as `Fetcher`, and `tw deploy` no longer warns
that `env.<binding>` will be undefined. Functions, `RpcTarget` stubs and
streams can't be RPC values (`rpc_not_forwardable`); a missing target is
`service_not_found`.

A tailnet call between objects or workloads on the **same host** now works
without `tw up --allow-sibling-egress`: netd delivers it in process to the
destination's ingress, after the same netmap and packet-filter checks a call
from another host gets (so `addMcpServer` to an MCP server on the same host,
and clients of the `lock` workload on its host, work). `--allow-sibling-egress`
now only makes those calls hairpin over WireGuard.

Operator action: mgmt gains `GET /v1/tenants/{id}/workloads/{workload}/service-bindings/{binding}`
(host role). A deployment with `services` is placed only on hosts that
advertise the `service-bindings` feature, so upgrade mgmt and hosts first.

#### static-assets-278

wrangler `assets` (static files) now work. `tw deploy` and `tw dev` read
`assets.directory` and ship its files with the Worker; the host serves them
with Cloudflare's semantics: `Content-Type`, `ETag` and `304 Not Modified`,
`html_handling`, `not_found_handling` (`single-page-application`,
`404-page`, `none`), `run_worker_first` (so the Worker can check
`getCaller(req)` before a file is served) and `env.ASSETS.fetch()`. `tw dev`
reloads when a file changes. `.assetsignore` is honoured, and `_redirects`
and `_headers` work with Cloudflare's syntax (`tw` rejects a bad line
before uploading). A config with `assets` and no `main` deploys as a site
with no Worker. The files
count against the 64 MiB bundle. `tw types` types the binding as `Fetcher`.
The `assets: not supported` warning is gone. Try it with
`tw init my-site --template static-site` (docs/wrangler.md#assets).

Operator action: upgrade hosts before deploying an app with `assets`. A
bundle with `assets` needs the new `assets` host feature, so mgmt places it
only on upgraded hosts.

#### tcp-egress-294

Workers and Durable Objects can open raw TCP sockets. Stock `connect()`
from `cloudflare:sockets` now works, so database and cache drivers built for
Workers (postgres.js, and others that use `connect()`) reach a server on your
tailnet. A socket gets the identity and policy of `fetch()`:

- From a facet-mode Durable Object it leaves as the object's own node.
- From the Worker and from plain-DO objects it leaves as the workload node.

The same refusals apply (`forbidden_destination`, `peer_not_visible`,
`internet_egress_unavailable` under `tailnet.egress.internet`). `tw kill`
resets an object's open sockets. Each flow is a trace span and an `egress`
audit record (bytes and duration), and each refusal is a `deny` record.

`ctx.tailnet.connect()` is built. It returns the same socket, and a refusal
rejects `opened` with a typed `TailnetError`. `{ tls: "netd" }` has the host
do TLS to the destination. In a plain-DO object it throws `not_supported`.
`tailnet.connects` entries can name a port (`"tag:db:5432"`), so `tw deploy`
checks and prints the grant for that port. Recipe:
docs/recipes.md#connect-to-postgres-on-your-tailnet. Design: ADR-052.

Not yet: `secureTransport: "on"` / `"starttls"` on stock `connect()`
(workerd can't hand a TLS socket to tailworks' egress). On the tailnet, turn
the driver's TLS off: WireGuard already encrypts the flow. Each object has at
most 256 open sockets (`socket_limit`).

Operator action: upgrade hosts before deploying apps that use `connect()`.
On an older host `connect()` still fails.

#### ui-console-workload-node-logs

The admin UI now shows logs. A workload's logs page
(`/ui/tenants/<tenant>/workloads/<workload>/logs`, linked from the
deployment, tenant and overview pages) has two tabs: **Requests** shows the
request records newest first, with each request's `console.*` lines and
exceptions, and filters by node, status, caller, trace and errors only.
**Console output** shows the workload's raw output. Each node (object) page
links to `/ui/objects/<id>/logs`, which shows that node's records. The pages
refresh every 5 s, so they follow the log, and they work for workloads with
replicas. They read the same `GET /v1/…/logs` as `tw logs`, so there is no
API change.

### Fixes

#### cloudflare-examples-compat-suite

`tw deploy --wrangler` (and `tw dev --wrangler`) now runs wrangler with the
project's `node_modules/.bin` first on PATH, as `npm run deploy` does. A
wrangler `build.command` that calls a locally installed tool (for example
`esbuild …` in Cloudflare's `durable-chat-template`) used to fail with
`command not found`.

A Python Worker (`main: *.py` or the `python_workers` flag) is now refused
with `not_supported: Python Workers are not supported`, instead of
esbuild's "No loader is configured for .py files".

New: `make e2e-compat` deploys 30 of Cloudflare's own example projects,
unmodified, to a real host on a real tailnet and calls each one as its
README does (`e2e/compat/README.md`).

#### deps-workerd-1.20261121.1

The pinned workerd moves from 1.20261118.1 to 1.20261121.1. `fetch()` now
rejects with a `TypeError` when a response head doesn't parse
(cloudflare/workerd#8535), `Body.formData()` rejects with the body stream's
error (#8679), `new Request(request, init)` leaves the original body usable
when it throws (#8681), and `TextDecoder` keeps its state after a fatal
streaming error (#8658). In `node:net`, connect failures to unknown hosts carry
Node's `ENOTFOUND` properties (#8648) and IDN hosts are converted to ASCII
(#8709). Apps don't need changes.

Operator action: workerd moves to 1.20261121.1.

#### fix-268

The `ai-agent` template now works when you follow its README. Its default
`vars.MCP_URL` was `http://mcp/mcp`, which named no node: a workload's node
is `tw-<workload>` (with `tw up`'s default `--hostname-prefix`), so the
agent got `peer_not_visible` even with the `mcp` template deployed. The
default is now `http://tw-mcp/mcp`, and the `node-workflow` README uses the
same address. The README walks through the whole two-workload setup:
deploying `mcp` under that name, the capability grant that gives the agent
its tools, what a working reply looks like, and that the scripted model
ignores the prompt. `tw init --template ai-agent` and the template listings
say it needs `mcp`. Apps already made from the template keep their old
`MCP_URL`: set it to `http://tw-mcp/mcp` (or `tw deploy --var MCP_URL=…`).

#### fix-288-early-response

A Worker or Durable Object that answers a request without reading its body
(a killed object's 410, a handler that rejects an upload with 401 or 413)
now reaches the caller with that answer. Before, when the body was about
16 KB or more, the caller often got `503 upstream_unavailable` ("write:
broken pipe" or "socket is not connected") instead.

#### fix-303

A Worker's `fetch`, a Durable Object and a Workflow no longer see the
internal `x-tw-object` header in `request.headers`. netd sets it so hostd
can route the request to the right object; hostd now removes it (and any
other internal `x-tw-*` routing header) before the request reaches tenant
code, so apps that log, sign or forward all request headers no longer carry
a tailworks object ID. Use `getCaller` and `request.cf` for the caller.

#### policy-define-connects-tags

`tw policy` is easier to act on:

- `tw policy --apply` and `tw deploy --apply-policy` now handle a
  `tailnet.connects` target that is another tailworks app's tag before that
  app is deployed (say `tag:tw-wl-mcp`). Before, the tag had no `tagOwners`
  entry, so tailworks left the grants to it for you to add, and the snippet
  `tw policy` printed was rejected by the control plane (a grant to an
  undefined tag). Now tailworks adds the tag's `tagOwners` entry (the one
  deploying that app would add) and writes the grants; the printed snippet
  includes it too. Tenants with their own owner tag (teams) still define
  such tags themselves: the tag may be another team's.
- `tw policy --apply` prints one report: the checks, what it will add, and
  after writing either "run tw deploy" or what is still missing. It no
  longer prints the whole report a second time or shows policy ETags.
- What tailworks won't write is listed once, as a short reason, and stays in
  the snippet to paste.
- An app whose workload and object tags both need the same grant gets one
  grant with both sources, not one per tag. `tw policy` also names which
  node carries each of the app's tags.

The preflight result has a new `undefinedConnects` field.

#### release-rehearsal-fixes-4

The `node-workflow` template now builds from an installed release. Before,
`tw dev` and `tw deploy` failed with `Cannot find package 'esbuild'`
because create-tailworks loaded esbuild from its own install directory,
which a release doesn't include. It now uses the app's own esbuild, and the
template lists esbuild as a dependency.

Operator action: in an app made from the `node-workflow` template with an
earlier release, run `npm install --save-dev esbuild@0.28.2`.

## v0.4.0 (2026-11-23)

workerd 1.20261118.1.

### Breaking

#### feat-161-worker-internet-egress

Workers now have internet egress, on by default, as on Cloudflare
(ADR-049, #161). A Worker's, Durable Object's or Node
app's `fetch("https://api.example.com/...")` now works instead of failing
with `internet_egress_unavailable`. The request leaves from the host's own
network, not from a tailnet node, so the API sees the host's address (each
host has its own) and no tailnet identity. Tailnet egress is unchanged.

An SSRF guard always applies: loopback, private (RFC 1918, ULA),
link-local (including cloud metadata at `169.254.169.254`), CGNAT and
tailnet ranges and the host's own addresses are refused with
`forbidden_destination`. The check is on the address actually dialled,
so a DNS name that resolves to any such address is refused too. Names
under `.internal`, `.local`, `.localhost`, `.lan` and other special-use
suffixes are never looked up. The first internet flow per object and
destination is an `egress` audit record.

`tailnet.egress.internet` in tailworks.jsonc is now one setting for
Workers and containers: `false` (or `[]`) turns internet egress off, a
list of hosts limits it, and `true` also lets containers started with
`enableInternet` reach any public host. When it is absent, Workers may
reach any public host and containers none, as before.
`internet_egress_unavailable` now means internet egress is turned off by
config. `tw-hostd` has a new `-worker-internet` flag (`direct`, the
default, or `off`), and hosts advertise the `worker-internet` feature,
which a bundle that uses `true` or `false` needs.

Operator action: workloads without `tailnet.egress.internet` gain internet
egress as soon as their host runs this release, without a redeploy. To
keep a workload off the internet, set `"egress": {"internet": false}` (or
`[]` while some hosts are still on an older release) and redeploy it
before upgrading, or run `tw-hostd -worker-internet=off`. Workloads with an
allowlist keep it for containers, and their Workers may now reach the
listed hosts.

### Security

#### fix-148-seal-cf

A caller in `request.cf` is now sealed. hostd seals the caller of every
tailnet request with an HMAC under the instance's key, and the platform
checks the seal before a Durable Object, the Worker or an audit
`actingFor` uses it. Tenant code that forwards a request in-process with a
caller it made up (a Durable Object stub `fetch`, or a `Request` passed by
RPC to a facet object) now delivers no caller, so `getCaller()` throws
`no_identity`. Forwarding the request you received still carries its
caller. A seal lasts five minutes and can be replayed only for the same
real caller, inside the same workload (RT3-08 / H08, #148).

#### fix-151-vmhelper-base

tw-vmhelper now decides for itself which microVM may become a base
snapshot. hostd marks the VM it boots for the base (`StartRequest.Base`),
and the helper refuses `snapshot-base` on every other VM (a claimed pool
VM, a VM with a Durable Object volume, a restored copy) and refuses to
attach a volume to the base VM. Before, it accepted any VM that still had
a free volume slot, which included a claimed workload without a volume.

Upgrade: the field is additive and the helper protocol stays at 2. A newer
hostd with an older helper works as before (the helper ignores the field).
An older hostd with a newer helper gets its `snapshot-base` refused, logs
"microVM base snapshot failed; booting instead of restoring", and boots
VMs cold until hostd is upgraded too. Only hosts with microVM snapshots
turned on are affected.

#### fix-156-placement-poison

Smart placement bounds what a host's path report can claim. A huge `rttMs`
or `ageMs` used to overflow, so a host could make its own path look like the
best one, or keep a measurement fresh for ever. mgmt now clamps a reported
RTT to 1 minute and an age to 1 hour, and placement ignores stored
measurements outside those bounds. `docs/security-model.md` now says what a
compromised host's path reports can and can't do (ledger H23).

#### fix-158-warm-keys

Warm keys (pre-minted, preauthorized single-use join keys that make new
objects start faster) no longer outlive the mgmt that holds them. `tw down`
now revokes every unused warm key with Tailscale and deletes it from mgmt's
custody as mgmt stops (before, only `tw down --purge` did; otherwise they
stayed in custody until they expired, up to 30 min). `tw tenant rm` already
revoked them. `tw status` shows how many warm keys each tenant has in
custody, and `GET /v1/tenants/{id}` has a new `warmKeys` count (also in
`tw status --json`).

Two narrow leaks are closed too: a warm key being minted when mgmt shut
down, and one minted while `tw tenant rm` ran, could stay live at Tailscale
until it expired. Both are now revoked.

tw-mgmt has a new flag, `-revoke-warm-keys-on-exit` (off by default; `tw up`
sets it). Leave it off for mgmt replicas that share a store, or every
replica restart revokes the shared pool.

Operator action: none. After a `tw up` restart (including `tw upgrade`) the
pool refills on the next create or deploy.

#### fix-175-seatbelt-reads

On macOS, the process-tier Seatbelt profile now allows reads only from the
OS dirs (`/System`, `/usr`, `/bin`, `/sbin`, `/etc`, `/opt`, `/dev`, the
time zone database), the runtime binary, the Node install prefix and the
workload's own dirs. Before, a workload could read anything your user can
read outside a deny list (`/tmp`, `/var/folders`, shared dirs, other
users' world-readable files). Its TCP rules are also IPv4-only now, so it
reaches its egress proxy and its own port on `127.0.0.1` but not on `[::1]`.

A Node app that reads files outside its own dirs (for example under `/tmp`
or `/Library`), or listens on `localhost` (which Node resolves to `::1`)
instead of `$HOST`, now gets `EPERM`. `tw-hostd -sandbox seatbelt-legacy`
still runs the old files-only profile for one release.

#### fix-185-154-ingress-controls

Public ingress refuses paths with control characters (`%00`–`%1F`, `%7F`)
with `400 bad_request`, counted in the `public_rejected` summary like other
bad paths, so NUL, ESC and CR/LF never reach your app. New object names
containing a C0 control, DEL, a C1 control or a bidi control are refused
with the new error code `400 bad_object_name` (hostd ensure/admit and mgmt
`POST /v1/objects`). Objects that already have such a name are not renamed
or deleted. `docs/public-ingress.md` now says that apps receive the path
decoded once and should not decode it again.

Operator action: none. In a mixed-version fleet, an upgraded hostd or an
upgraded mgmt is enough to refuse such names.

#### fix-211-killed-do-rpc

A killed plain Durable Object (`"egress": "workload"`) no longer runs tenant
code through its RPC methods. Before, only its `fetch` checked the kill, so
a stub kept from before `tw kill`, or the raw binding from
`import { env } from "cloudflare:workers"`, could still call its methods.
Now every method or getter reached from outside the object fails with
`[killed]` (the caller's request gets `410 killed`), and its `alarm` and
WebSocket handlers do nothing. A facet object's platform host refuses to
start a killed object's code by any path.

#### fix-facet-host-rpc

A facet object's platform host no longer answers tenant code on its
internal methods. The Worker's raw binding (`import { env } from
"cloudflare:workers"`) and a facet's bindings both reach that host, and
workerd exposes a Durable Object's methods over RPC. Its helpers are no
longer methods, and the calls only the platform makes (kill, container
intercept, alarm delegation) now need a key only the platform holds, so
tenant code can no longer start an object hostd did not admit, set its
alarm, or kill it without `tw kill`.

#### fix-lan-bind-exposure

A sandboxed Node app can now be reached only through tailworks' ingress.
Before, an app that ignored `HOST` and called `listen(PORT)` (which binds
every interface), or that opened its own listener on `0.0.0.0`, could be
reached on its port at the host's LAN address, without WireGuard identity
or tailnet ACLs. That was possible on both macOS and Linux.

hostd now owns the app's listener. On Linux it passes `127.0.0.1:<PORT>`
to the app as fd 3, and a seccomp rule makes any other `listen()` a no-op.
On macOS the app listens on a unix socket in its instance dir, and hostd
forwards `127.0.0.1:<PORT>` to that socket for self-calls. A preload points
`server.listen(PORT)` at hostd's listener, so apps need no change.

Behaviour change: under a sandbox, a listen on any port other than `PORT`
(or a native module's own TCP listener) now fails. On Linux kernels with
Landlock ABI < 4 it returns success instead, but the socket never accepts
connections.

#### sec-155-svc-caps

App capabilities on calls through a Tailscale Service now match the policy
(H22, #155). Before, a workload (and `tw-mgmt` behind `svc:tw-mgmt`) worked
out a caller's caps as if the call had gone to the node's own address. So on
a call through the Service VIP, `caps()` was missing the caps of grants to
the `svc:` name, and it showed the caps of grants to the workload's tags even
though the caller hadn't dialed the node. Now a call through the VIP gets
exactly the caps of grants whose `dst` is the `svc:` name. A call to the
node's own name or address gets the caps of grants to its tags, as before.

`tw deploy` and `tw policy` warn (`! preflight  access:`) for each caller
whose caps are on the workload tags but not on its `svc:` name, and print the
grant to add. `tw policy` also prints the caller grant to the `svc:` name
(`serviceCallerGrant` in `--json`).

Operator action: this can take away caps that callers of a Service used to
get. If a caller of a workload behind a Service gets its app capabilities
from a grant to the workload's tags, for example

    {"src": ["tag:agent"], "dst": ["tag:tw-wl-support"], "app": {"example.com/cap/mcp": [{"tools": ["lookup_order"]}]}}

then add the same `app` to its grant to the Service, or add one:

    {"src": ["tag:agent"], "dst": ["svc:support"], "ip": ["tcp:80"], "app": {"example.com/cap/mcp": [{"tools": ["lookup_order"]}]}}

Run `tw policy` in the app's directory to list the grants to add (`tw deploy`
prints the same warnings). For HA mgmt behind `svc:tw-mgmt`, the admin cap must be on the
grant to `svc:tw-mgmt`, as `docs/services.md` already shows:

    {"src": ["autogroup:admin"], "dst": ["svc:tw-mgmt"], "ip": ["tcp:80"], "app": {"github.com/rosskukulinski/tailworks/cap/admin": [{}]}}

Without it, admins who reach mgmt through the Service are no longer admins.
Workloads that aren't behind a Service, and single-mgmt `tw up`
installs (admins reach `tag:tw-mgmt` by node name), are unchanged.

### Upgrade actions

#### bench-114-node-density

A host's default node capacity now comes from its RAM: a quarter of it at
8 MiB per object node, at least 50 and at most 1000. Before, every host
advertised 1000. That figure is twice the measured cost of a node under
request load. Per-node memory and registration rates on Linux and macOS
are published in docs/limits.md ("Per-node memory" and "Registration
rate"), and `make bench` reproduces them. docs/INSTALL.md has a sizing
section.

Operator action: a host with less than 32 GiB of RAM now advertises fewer
than 1000 nodes (an 8 GiB host 256, a 16 GiB host 512). To keep the old
figure, pass `tw-hostd -capacity-nodes 1000`.

#### feat-115-limits

Process-tier workloads now have a V8 heap cap: each isolate in a workerd
(the Worker and each Durable Object class) is capped at 1024 MiB
(`tw-hostd -workerd-heap-mib`), and a Node-tier app runs with
`--max-old-space-size=2048` (`tw-hostd -node-heap-mib`) unless its
`node.args` or `NODE_OPTIONS` set their own. Past the cap the workload's
process aborts and hostd restarts it, so one runaway allocation can't take
the host's memory. `-1` turns either cap off.

The mgmt API rate-limits its tailnet callers: each WhoIs node may make 100
requests/s (bursts of 200), each host 1000/s (bursts of 2000), and non-host
callers together hold at most 256 requests at once. Over a limit is the new
error code `429 rate_limited` with `Retry-After`. mgmt's own node (the
operator console) and the local socket are not limited. Configure with
`tw-mgmt -api-rps`, `-api-host-rps` and `-api-inflight` (`-1` = off).

`docs/security-model.md` now states what availability isolation each tier
gives (the process tier gives none beyond the heap cap), and
`docs/limits.md` gives the reason for every limit tailworks deliberately
doesn't set.

Operator action: none, unless a workload legitimately needs a V8 heap over
1 GiB (raise `-workerd-heap-mib`) or a script drives the API faster than
100 requests/s from one node (raise `-api-rps`).

#### feat-116-policy-apply

`tw policy --apply` and `tw deploy --apply-policy` write an app's missing
policy lines to the tailnet policy for you, so you no longer have to paste
them into the admin console. That covers the `tagOwners` of its tags, the
`tailnet.connects` grants, and `tag:tw-public` with its funnel `nodeAttrs`.
tw prints the lines first and asks before writing; pass `--yes` when there
is no terminal. mgmt then merges in only what is missing. Comments are kept,
nothing is changed or removed, and nothing outside `tag:tw*` is written.
It validates the result and writes it with `If-Match`. If the policy changed
in the meantime, it retries once, then fails with `policy_conflict`. Each
write is audited as `policy_apply`. The new route is
`POST /v1/tenants/{id}/workloads/{workload}/policy`. It is for admins only,
and `dryRun=true` gives a plan without writing. The new error codes are
`policy_conflict` and `policy_write_denied`. `tw deploy --json` gains a
`policy` event.

Operator action: to use it, the tenant's OAuth client needs the Policy File
write scope. If it doesn't have that scope, paste the snippet `tw policy`
prints, as before.

#### feat-161-worker-internet-egress

Workers now have internet egress, on by default, as on Cloudflare
(ADR-049, #161). A Worker's, Durable Object's or Node
app's `fetch("https://api.example.com/...")` now works instead of failing
with `internet_egress_unavailable`. The request leaves from the host's own
network, not from a tailnet node, so the API sees the host's address (each
host has its own) and no tailnet identity. Tailnet egress is unchanged.

An SSRF guard always applies: loopback, private (RFC 1918, ULA),
link-local (including cloud metadata at `169.254.169.254`), CGNAT and
tailnet ranges and the host's own addresses are refused with
`forbidden_destination`. The check is on the address actually dialled,
so a DNS name that resolves to any such address is refused too. Names
under `.internal`, `.local`, `.localhost`, `.lan` and other special-use
suffixes are never looked up. The first internet flow per object and
destination is an `egress` audit record.

`tailnet.egress.internet` in tailworks.jsonc is now one setting for
Workers and containers: `false` (or `[]`) turns internet egress off, a
list of hosts limits it, and `true` also lets containers started with
`enableInternet` reach any public host. When it is absent, Workers may
reach any public host and containers none, as before.
`internet_egress_unavailable` now means internet egress is turned off by
config. `tw-hostd` has a new `-worker-internet` flag (`direct`, the
default, or `off`), and hosts advertise the `worker-internet` feature,
which a bundle that uses `true` or `false` needs.

Operator action: workloads without `tailnet.egress.internet` gain internet
egress as soon as their host runs this release, without a redeploy. To
keep a workload off the internet, set `"egress": {"internet": false}` (or
`[]` while some hosts are still on an older release) and redeploy it
before upgrading, or run `tw-hostd -worker-internet=off`. Workloads with an
allowlist keep it for containers, and their Workers may now reach the
listed hosts.

#### fix-158-warm-keys

Warm keys (pre-minted, preauthorized single-use join keys that make new
objects start faster) no longer outlive the mgmt that holds them. `tw down`
now revokes every unused warm key with Tailscale and deletes it from mgmt's
custody as mgmt stops (before, only `tw down --purge` did; otherwise they
stayed in custody until they expired, up to 30 min). `tw tenant rm` already
revoked them. `tw status` shows how many warm keys each tenant has in
custody, and `GET /v1/tenants/{id}` has a new `warmKeys` count (also in
`tw status --json`).

Two narrow leaks are closed too: a warm key being minted when mgmt shut
down, and one minted while `tw tenant rm` ran, could stay live at Tailscale
until it expired. Both are now revoked.

tw-mgmt has a new flag, `-revoke-warm-keys-on-exit` (off by default; `tw up`
sets it). Leave it off for mgmt replicas that share a store, or every
replica restart revokes the shared pool.

Operator action: none. After a `tw up` restart (including `tw upgrade`) the
pool refills on the next create or deploy.

#### sec-155-svc-caps

App capabilities on calls through a Tailscale Service now match the policy
(H22, #155). Before, a workload (and `tw-mgmt` behind `svc:tw-mgmt`) worked
out a caller's caps as if the call had gone to the node's own address. So on
a call through the Service VIP, `caps()` was missing the caps of grants to
the `svc:` name, and it showed the caps of grants to the workload's tags even
though the caller hadn't dialed the node. Now a call through the VIP gets
exactly the caps of grants whose `dst` is the `svc:` name. A call to the
node's own name or address gets the caps of grants to its tags, as before.

`tw deploy` and `tw policy` warn (`! preflight  access:`) for each caller
whose caps are on the workload tags but not on its `svc:` name, and print the
grant to add. `tw policy` also prints the caller grant to the `svc:` name
(`serviceCallerGrant` in `--json`).

Operator action: this can take away caps that callers of a Service used to
get. If a caller of a workload behind a Service gets its app capabilities
from a grant to the workload's tags, for example

    {"src": ["tag:agent"], "dst": ["tag:tw-wl-support"], "app": {"example.com/cap/mcp": [{"tools": ["lookup_order"]}]}}

then add the same `app` to its grant to the Service, or add one:

    {"src": ["tag:agent"], "dst": ["svc:support"], "ip": ["tcp:80"], "app": {"example.com/cap/mcp": [{"tools": ["lookup_order"]}]}}

Run `tw policy` in the app's directory to list the grants to add (`tw deploy`
prints the same warnings). For HA mgmt behind `svc:tw-mgmt`, the admin cap must be on the
grant to `svc:tw-mgmt`, as `docs/services.md` already shows:

    {"src": ["autogroup:admin"], "dst": ["svc:tw-mgmt"], "ip": ["tcp:80"], "app": {"github.com/rosskukulinski/tailworks/cap/admin": [{}]}}

Without it, admins who reach mgmt through the Service are no longer admins.
Workloads that aren't behind a Service, and single-mgmt `tw up`
installs (admins reach `tag:tw-mgmt` by node name), are unchanged.

### Features

#### bench-114-node-density

A host's default node capacity now comes from its RAM: a quarter of it at
8 MiB per object node, at least 50 and at most 1000. Before, every host
advertised 1000. That figure is twice the measured cost of a node under
request load. Per-node memory and registration rates on Linux and macOS
are published in docs/limits.md ("Per-node memory" and "Registration
rate"), and `make bench` reproduces them. docs/INSTALL.md has a sizing
section.

Operator action: a host with less than 32 GiB of RAM now advertises fewer
than 1000 nodes (an 8 GiB host 256, a 16 GiB host 512). To keep the old
figure, pass `tw-hostd -capacity-nodes 1000`.

#### feat-115-limits

Process-tier workloads now have a V8 heap cap: each isolate in a workerd
(the Worker and each Durable Object class) is capped at 1024 MiB
(`tw-hostd -workerd-heap-mib`), and a Node-tier app runs with
`--max-old-space-size=2048` (`tw-hostd -node-heap-mib`) unless its
`node.args` or `NODE_OPTIONS` set their own. Past the cap the workload's
process aborts and hostd restarts it, so one runaway allocation can't take
the host's memory. `-1` turns either cap off.

The mgmt API rate-limits its tailnet callers: each WhoIs node may make 100
requests/s (bursts of 200), each host 1000/s (bursts of 2000), and non-host
callers together hold at most 256 requests at once. Over a limit is the new
error code `429 rate_limited` with `Retry-After`. mgmt's own node (the
operator console) and the local socket are not limited. Configure with
`tw-mgmt -api-rps`, `-api-host-rps` and `-api-inflight` (`-1` = off).

`docs/security-model.md` now states what availability isolation each tier
gives (the process tier gives none beyond the heap cap), and
`docs/limits.md` gives the reason for every limit tailworks deliberately
doesn't set.

Operator action: none, unless a workload legitimately needs a V8 heap over
1 GiB (raise `-workerd-heap-mib`) or a script drives the API faster than
100 requests/s from one node (raise `-api-rps`).

#### feat-116-policy-apply

`tw policy --apply` and `tw deploy --apply-policy` write an app's missing
policy lines to the tailnet policy for you, so you no longer have to paste
them into the admin console. That covers the `tagOwners` of its tags, the
`tailnet.connects` grants, and `tag:tw-public` with its funnel `nodeAttrs`.
tw prints the lines first and asks before writing; pass `--yes` when there
is no terminal. mgmt then merges in only what is missing. Comments are kept,
nothing is changed or removed, and nothing outside `tag:tw*` is written.
It validates the result and writes it with `If-Match`. If the policy changed
in the meantime, it retries once, then fails with `policy_conflict`. Each
write is audited as `policy_apply`. The new route is
`POST /v1/tenants/{id}/workloads/{workload}/policy`. It is for admins only,
and `dryRun=true` gives a plan without writing. The new error codes are
`policy_conflict` and `policy_write_denied`. `tw deploy --json` gains a
`policy` event.

Operator action: to use it, the tenant's OAuth client needs the Policy File
write scope. If it doesn't have that scope, paste the snippet `tw policy`
prints, as before.

#### feat-120-backup-migrate

`tw backup [--out <dir>]` backs up a running install: a consistent copy of
mgmt's SQLite store, custody, the ID secret, mgmt's node state and
`tw.json`, with a `backup.json` that says what is and isn't included.
`tw restore <dir>` puts a backup (or a `tw upgrade` backup) back with
tailworks stopped. It keeps the state it replaces and runs the restore
fence.

`tw-mgmt migrate --from sqlite --to-file <dsn file>` copies a stopped
install's SQLite store into an empty Postgres database in one transaction,
then fences it. `tw up --db-file <file>` (or `--db`) runs mgmt on that
store, and `--custody setec --setec-url` uses setec custody on a new
install. docs/postgres.md covers when to switch, backups with Postgres, and
HA replicas, which still run `tw-mgmt` directly.

A store object on a host whose copy is ahead of mgmt's journal (after a
restore or an upgrade's rollback) now starts over from the journal.
Before, its writes kept failing with `store_conflict`.

#### feat-120-quotas-retention

Per-tenant storage quotas, usage, disk checks and retention (#120).

- `tw tenant set --max-store-bytes 20GiB --max-queue-bytes 2GiB --max-stores 50`
  bounds what one tenant keeps in mgmt: all its KV, D1 and R2 journals, all
  its queued messages, and how many stores it has. A write past a quota fails
  `429 storage_quota_exceeded`; deletes and overwrites that don't grow a store
  still work. The quotas are unlimited unless set (`-` clears one).
- `tw tenant ls` shows each tenant's storage usage against its quotas
  (`GET /v1/tenants/{id}/usage`, which also lists its largest stores and queues).
- `tw doctor` checks the free space on the state dir's volume (`data_disk`) and
  warns when a store, queue or tenant quota is 80% full (`store_sizes`).
- Audit retention, off by default: `tw up --audit-max-age 2160h` or
  `--audit-max-records N` (`tw-mgmt -audit-max-age`, `-audit-max-records`)
  deletes each chain's oldest records and keeps a checkpoint, so what remains
  still verifies (`prunedThrough` in `GET /v1/audit/verification`). Each prune
  is audited (`audit_pruned`).
- Request records, off by default: `tw up --request-log-max-age 168h`
  (`tw-hostd -request-log-max-age`) drops request records older than that.
- `tw up`'s `mgmt.log` and `hostd.log` now rotate at 32 MiB (one previous file kept).

Operator action: none to upgrade. Two new migrations add three `tenants`
columns and the `audit_checkpoints` table. The audit table's append-only
guard now lets the pruner delete records its checkpoint covers; while an
older tw-mgmt replica is still running against the same Postgres store, its
start reinstalls the older guard and pruning waits for the next pass after
the upgrade finishes.

### Fixes

#### deflake-196-lock-renew

The lock template's client (`templates/lock/src/client.ts`): `withLock` now
throws `lease_expired` when the lease's deadline passed before your function
returned, even if its expiry timer hadn't fired yet (a busy event loop). It
used to return normally, though the work may have outlived the lease. Apps
that copied `client.ts` from an earlier template can copy it again.

#### deflake-210-cli-e2e

`tw deploy` no longer ends in `identity_pending` ("not ready after 3m0s
(status active, node minted)") when it runs while a freshly started host is
still bringing up the previous deployment of the same workload, for example
right after `tw up`. The host's node joined, but its ready report still
carried the old lease epoch, and mgmt refused it with `lease_lost`. The host
now refreshes the epoch from mgmt and sends the report again.

#### fix-200-cached-rejoin

A node that the coordination server rejects after it came up is now
re-minted under the same hostname instead of staying "ready" on a dead
device. This happened after a host restart when the node had a saved
netmap cache (it comes up from the cache before control answers), and when
a running node's key expired or its device was removed. The host closes the
dead node, joins a new one with a fresh key, and reports the new node to
mgmt. A node that is being killed or stopped is not brought back.

#### perf-245-real

After a reboot, tw is healthy again about 1 s after its service starts.
It used to take about 30 s: the host agent's first request to mgmt left
before the tailnet knew the route, and it waited out TCP's retransmits.
`systemctl --user restart tw` no longer sometimes takes 5 s extra. A
tailnet node could wait out a 5 s grace on close for a local connection
nobody was using. On a Linux VM against production control, restart to
healthy went from 8.0 s to 3.0 s (two-process layout) or 1.4 s
(single-process), and reboot to healthy went from 38 s to 7.3–7.7 s.

#### perf-245-up-down

`tw down` and `systemctl --user restart tw` no longer take 5 s extra: mgmt
stopped its node while the HTTPS certificate prefetch was still waiting on
the node, and the node waited out a 5 s grace for it. `tw up` no longer
waits for its first network check and a relay (DERP) connection before
mgmt serves: it is ready once mgmt's node is logged in. On a Linux VM,
`tw up --service` went from 3.5 s to 0.5 s and `tw down --service` from
5.1 s to 0.25 s. tw also keeps serving the local CLI right after a restart
while the relay is unreachable, for example during a boot before the
network is up. On `tw down`, mgmt revokes its unused warm keys 8 at a time
instead of one by one.

#### perf-tw-up-keyfile

`tw up` is faster: it no longer joins mgmt's tailnet node itself and then
closes it for tw-mgmt to open again. Each node start costs about a second
of round trips to Tailscale's control plane, and `tw up` now does one
(two with `--separate-host`) instead of two (three). On a Linux VM against
production control, `tw up --service` to ready went from 3.8 s to
about 2.5 s (single process) and from 5.4 s to 4.2–4.5 s
(`--separate-host`). On macOS, `tw up` went from about 3.1–3.5 s to about
1.8–2.0 s.

On the first start, `tw up` now hands mgmt its single-use join key in
`<state>/mgmt/join.env` (0600, in mgmt's 0700 state dir) instead of using
it in-process. mgmt deletes the file once it has read the key; a failed
start deletes it too, and so does `tw up` when it returns. The key is
pre-authorized, tagged `tag:tw-mgmt` and expires within 5 minutes. A
host's own join file already worked this way. If mgmt's join fails, `tw
up` reports control's reason and stops the supervisor (on a first
`tw up --service`, it also removes the service).

#### test-113-linux-matrix

Idle pre-joined pool nodes (ADR-031) now rejoin from saved state when
tailworks restarts or the host reboots. Before, they stayed offline while
mgmt still listed them as ready, so the first create of their class after a
restart registered a new node instead of using the warm one, and the old
device was left behind.

## v0.3.0 (2026-11-21)

workerd 1.20261118.1.

### Security

#### deps-112-hygiene

tw-mgmt's API request validation uses kin-openapi v0.149.0 (was v0.142.0),
which fixes eight advisories that govulncheck found reachable from tw-mgmt,
among them unauthenticated panics on a malformed request
(GO-2026-6783, GO-2026-6112). How tailworks tracks and ships
fixes for advisories in what it bundles (Go modules, workerd, Tailscale,
Firecracker, the guest kernel) is now written down in
docs/RELEASING.md, "Upstream advisories".

#### docs-118-security-refresh

The security docs match the code again. `security/THREAT-MODEL.md` describes the
process-tier sandboxes as they are (Seatbelt on macOS; Landlock and seccomp on
Linux, which confine TCP only with Landlock ABI 4 or later) and adds the
boundaries for `/mcp`, public ingress, upgrades and the hosts' push API.
`docs/security-model.md` lists the `/mcp` and release-signature boundaries. Every
open item in `security/LEDGER.md` now has a GitHub issue with the `security`
label, and every claim the ledger marks pinned names a test that drives the
code tailworks runs. No behaviour changed.

#### fix-121-seatbelt

macOS: the process-tier Seatbelt profile is now strict. A workerd or Node
app can write only its own dirs, open no network except its own unix
sockets and the TCP ports hostd gives it (a Node app: its egress proxy and
its own port), signal only itself and its children (not tw-hostd, tw-mgmt or
other workloads), and exec only its runtime, its own dirs and the OS dirs.
Node-tier egress on macOS is now reported as `enforced` in `tw status`, and
`tw doctor`'s sandbox check also probes the write and signal denials.

Operator action: none. If the strict profile breaks a workload, start
tw-hostd with `-sandbox seatbelt-legacy` (the previous files-only profile;
kept for one release) and report it.

#### fix-149-uffd-validate

Linux microVM hosts: `tw-vmhelper` now validates the guest memory region table that Firecracker sends when a VM is restored from a snapshot (page size, alignment, sizes, overflow, bounds against the snapshot memory file, overlap). A malformed table, which only a tenant that had already escaped its guest into Firecracker could send, used to crash the root helper and drop every VM on the host; now it fails that one VM's start. The helper also recovers from a panic in any one connection or VM session instead of exiting.

#### fix-150-terminal-escapes

`tw` no longer prints tenant- or internet-controlled text raw. Before, a
public request path, an object name, a tenant's audit note or a line of
console output could carry terminal escape sequences, CR/LF or bidi
overrides. These could recolour or clear the operator's terminal, or forge
rows in `tw audit`. Human-readable output (`tw ls`, `tw audit`, `tw logs`,
`tw kill`, `tw deployments`, `tw previews`, `tw approvals`, the KV, R2,
queue and D1 listings, `tw status`, `tw host ls` and error messages) now
shows control characters escaped, as `\x1b`, `\r`, `\n`, `\u202e` and so
on. `--json` output decodes to the same values as before. DEL, C1
controls and bidi overrides, which encoding/json leaves raw, are now sent
as `\u` escapes.

#### fix-152-cron-overlap

Cron triggers: a `scheduled()` run now lasts until the promises it passes to
`ctx.waitUntil()` settle, as on Cloudflare, and is cancelled at the 15-minute
limit. Before, work left in `waitUntil` kept running after the run was
reported done, so the trigger's next run could start beside it. A timed-out
run is logged as `cron trigger timed out` (`outcome=exceededTimeout`).

#### fix-153-admit-cache

A killed object can no longer be brought back with a new tailnet node by
code that was allowed to create it before the kill. A kill now ends every
permission to create that name: the host forgets any pending create
admission and any public-create record for it, and refuses new admissions
for the name (`410 killed`) until it is purged. A tenant's deletion forgets
all of the tenant's admissions. The runtime's per-isolate admit cache keeps
only "this object exists" answers, for at most 60 seconds, and a plain
Durable Object's kill clears its entry.

#### fix-94-kill-window

`tw kill` no longer returns while the killed object can still answer through
its workload. When a host was already killing the object (the heartbeat had
picked up the kill), mgmt's kill push used to return at once, before workerd
had stopped the object, so a request through the workload could still reach
it for a moment. The push now waits for that kill to finish. If workerd does
not confirm the in-process kill, the host now reports the push as failed
instead of succeeded, and the next heartbeat tries again.

#### go-1.27.4

Binaries are now built with Go 1.27.4, which fixes GO-2026-6859 (a header
race in `net/http`'s `MaxBytesReader`). Building from source needs Go 1.27.4
or later.

### Upgrade actions

#### deps-workerd-1.20261118.1

The pinned workerd moves from 1.20261114.1 to 1.20261118.1. That fixes two
memory-safety issues in workerd's Rust JSG bindings (cloudflare/workerd#8401,
##8403) and several JSG garbage-collection issues, and fixes nested dynamic
imports (#8517, #8541). A `DigestStream` now stays alive while its sink runs
(#8533), and `CompressionStream` and `DecompressionStream` gain `"brotli"`
(#8483). Apps don't need changes.

Operator action: workerd moves to 1.20261118.1.

#### e2e-111-upgrade

`tw up` on a state dir that is already set up now keeps the settings it
was set up with (host ID, hostname prefix, control and API URLs,
`--ephemeral`, `--allow-sibling-egress`, `--local-dev`, warm keys, pool
nodes, heartbeat, …) unless you pass the flag again. Each flag left out
used to fall back to its default and was saved. `tw upgrade` restarts a
`tw up` that doesn't run as a service with `tw up --yes`, so after an
upgrade, or the rollback of a failed one, tailworks came back with those
defaults instead (another host ID, for example), and on a `--local-dev`
state the restart failed. `tw upgrade --plan` on a machine where tw isn't
running no longer lists a rollback step: there is no health check then.

Operator action: when upgrading **from v0.2.0**, a rollback restarts
v0.2.0's own `tw up`, which still has this bug. If an upgrade rolls back,
run `tw status` afterwards and, if needed, run `tw up` again with the flags
you originally set it up with (for example `--host-id`,
`--hostname-prefix`, `--ephemeral`). Installs that run as a service
(`tw up --service`) aren't affected.

#### fix-107-tenant-purge

`tw tenant rm` now deletes everything the tenant owns. Before, it left the
tenant's KV, D1 and R2 journals, queue messages, workload secrets, store
and queue data keys, volume keys, notification and telemetry settings and
its files on hosts behind, where no API could reach them. Now mgmt deletes
the tenant's custody entries (the crypto-shred), then every row of the
tenant in one transaction, and every host removes `tenants/<id>/` and the
tenant's R2 blobs at its next heartbeat (audited `tenant_purge_host`). The
`tenant_delete` audit record counts what was removed. If a delete fails part
way, run `tw tenant rm` again to finish it. Deleting a tenant no longer
releases the leases of another tenant whose ID matches it as a `LIKE`
pattern (`_`).

Operator action: hosts with an S3 R2 backend log the prefix
(`t/<tenant>/`) to delete by hand; mgmt cannot list that bucket. Custody
entries written before this release by workloads that were never deployed
(secrets only) are not indexed, so a tenant deleted later can leave them.

#### fix-121-seatbelt

macOS: the process-tier Seatbelt profile is now strict. A workerd or Node
app can write only its own dirs, open no network except its own unix
sockets and the TCP ports hostd gives it (a Node app: its egress proxy and
its own port), signal only itself and its children (not tw-hostd, tw-mgmt or
other workloads), and exec only its runtime, its own dirs and the OS dirs.
Node-tier egress on macOS is now reported as `enforced` in `tw status`, and
`tw doctor`'s sandbox check also probes the write and signal denials.

Operator action: none. If the strict profile breaks a workload, start
tw-hostd with `-sandbox seatbelt-legacy` (the previous files-only profile;
kept for one release) and report it.

### Features

#### fix-147-degraded-stores

mgmt now knows when a platform store is degraded (its object on a host stopped its replay at a journal entry it can't apply, `store_degraded`). The host reports it when it happens and when it heals; mgmt records it on the store (`degraded` on the stores API: the entry's seq, the error, the host and when), audits it (`store_replay_failed`), and shows it in `tw d1 list`, `tw kv namespace ls`, `tw r2 bucket ls`, `tw status` (a new `GET /v1/stores/degraded`) and the console's overview. New: `tw d1 repair <db> --skip <seq> --yes` (`POST …/stores/{kind}/{name}/repair`) deletes the one entry the database is degraded at from its journal, so every host's replay goes on to the next one and the writes after it are kept; it is audited (`store_repair`) and refused with the new error `store_not_degraded` for any other entry. docs/d1.md "Recovery" covers both ways out (skip, or rebuild from an export).

Operator action: none. The migration adds five columns to `stores`. A new tw-hostd against an older tw-mgmt logs a warning when a store is degraded (the report has nowhere to go) and otherwise works as before.

### Fixes

#### deflake-140

A host that self-fences (it lost its heartbeat to mgmt) now stops claiming
queue messages at once. Before, a consumer's long poll that was already
waiting could still claim a message sent in the first half second or so
after the fence. The host handed it back, since its workload was stopped,
but a fenced host must not claim anything.

#### deflake-182

A host restart no longer stalls an object for 2 minutes when control has expired the object's node key and its saved state is still marked logged in. That happens to a persistent object, or to an ephemeral one whose logout at shutdown didn't complete. hostd now detects the rejection within about 2 s and joins again under the same hostname with a fresh key. Before, the rejoin waited out the join timeout and held a join slot for the whole time.

#### deps-workerd-1.20261118.1

The pinned workerd moves from 1.20261114.1 to 1.20261118.1. That fixes two
memory-safety issues in workerd's Rust JSG bindings (cloudflare/workerd#8401,
##8403) and several JSG garbage-collection issues, and fixes nested dynamic
imports (#8517, #8541). A `DigestStream` now stays alive while its sink runs
(#8533), and `CompressionStream` and `DecompressionStream` gain `"brotli"`
(#8483). Apps don't need changes.

Operator action: workerd moves to 1.20261118.1.

#### e2e-111-upgrade

`tw up` on a state dir that is already set up now keeps the settings it
was set up with (host ID, hostname prefix, control and API URLs,
`--ephemeral`, `--allow-sibling-egress`, `--local-dev`, warm keys, pool
nodes, heartbeat, …) unless you pass the flag again. Each flag left out
used to fall back to its default and was saved. `tw upgrade` restarts a
`tw up` that doesn't run as a service with `tw up --yes`, so after an
upgrade, or the rollback of a failed one, tailworks came back with those
defaults instead (another host ID, for example), and on a `--local-dev`
state the restart failed. `tw upgrade --plan` on a machine where tw isn't
running no longer lists a rollback step: there is no health check then.

Operator action: when upgrading **from v0.2.0**, a rollback restarts
v0.2.0's own `tw up`, which still has this bug. If an upgrade rolls back,
run `tw status` afterwards and, if needed, run `tw up` again with the flags
you originally set it up with (for example `--host-id`,
`--hostname-prefix`, `--ephemeral`). Installs that run as a service
(`tw up --service`) aren't affected.

#### fix-106-d1-replay

A platform store (D1 in particular) no longer skips a journal entry it can't apply when it catches up or rebuilds from the journal, and no longer reports itself synced past it. It stops before the entry and is degraded: reads answer from what it applied, writes fail with the new error code `store_degraded` (`409` from the mgmt API, `D1_ERROR: [store_degraded] …` in a Worker), and it tries the entry again on later syncs. `tw d1 export` of a degraded database exports what applied, headed by a comment naming the failing entry; docs/d1.md "Recovery" has the steps to rebuild it.

#### fix-107-tenant-purge

`tw tenant rm` now deletes everything the tenant owns. Before, it left the
tenant's KV, D1 and R2 journals, queue messages, workload secrets, store
and queue data keys, volume keys, notification and telemetry settings and
its files on hosts behind, where no API could reach them. Now mgmt deletes
the tenant's custody entries (the crypto-shred), then every row of the
tenant in one transaction, and every host removes `tenants/<id>/` and the
tenant's R2 blobs at its next heartbeat (audited `tenant_purge_host`). The
`tenant_delete` audit record counts what was removed. If a delete fails part
way, run `tw tenant rm` again to finish it. Deleting a tenant no longer
releases the leases of another tenant whose ID matches it as a `LIKE`
pattern (`_`).

Operator action: hosts with an S3 R2 backend log the prefix
(`t/<tenant>/`) to delete by hand; mgmt cannot list that bucket. Custody
entries written before this release by workloads that were never deployed
(secrets only) are not indexed, so a tenant deleted later can leave them.

#### fix-110-supervise-exit

The supervisor (`tw __supervise`) now exits 1 when mgmt or the host stops
on its own: mgmt's listener failed after start (single process), or a
tw-mgmt or tw-hostd child kept exiting and the supervisor gave up (two
processes). It used to exit 0, which systemd (`Restart=on-failure`) and
launchd (`KeepAlive` on an unsuccessful exit) treat as a clean stop, so a
`tw up --service` install stayed down. A clean stop (`tw down`,
`systemctl --user stop`) still exits 0. The exit error (`mgmt_failed` or
`host_failed`) is in `tw logs --component supervisor`.

#### fix-117-worker-egress

A Worker's `fetch()` to an internet name (for example `https://api.github.com/`) is now refused with 403 `internet_egress_unavailable` and a one-line detail that links the gateway recipe (docs/recipes.md "Call an internet API"), instead of `peer_not_visible` with a hint about grants that could never help. A tailnet name that isn't in the netmap (a bare short name, a name under a tailnet's MagicDNS suffix, or any `*.ts.net` name) is still `peer_not_visible`. Nothing that was refused is now allowed. The README and docs now say plainly that Workers have no internet egress and that no setting turns it on; `tailnet.egress.internet` applies to containers only. Code that matched `peer_not_visible` for internet URLs should match `internet_egress_unavailable` as well.

## v0.2.0 (2026-11-17)

workerd 1.20261114.1.

### Breaking

#### delete-confirm-issue-72

Every command that deletes data or a tenant's resources now asks first:
`tw d1 delete`, `tw kv namespace delete`, `tw queues rm`,
`tw queues purge`, `tw r2 bucket rm`, `tw tenant rm` and `tw host rm`.
On a terminal it says what will be lost and asks you to type the name.
Without a terminal (a script, a coding agent, `--json`) it refuses with
`confirmation_required` and does nothing; add `--yes` to go ahead.
`tw d1 delete` without `--yes` now prompts on a terminal, and its refusal
code is `confirmation_required` (it was `bad_request`).

Operator action: scripts that run these commands need `--yes`.

#### observability-logs-metrics-traces-20

`tw logs <workload>` now prints one structured line per request, with filters (`--errors`, `--status`, `--trace`, …) and `--json` request records. Pass `--console` for the app's raw output, which used to be the default. tailworks also gains Prometheus `/metrics` and OTLP export of logs, metrics and traces (`tw telemetry`).

Operator action: scripts that read `tw logs` output need `--console`. tw-hostd and tw-mgmt now serve `/metrics` on port 9464 of their tailnet node by default (`-metrics-port 0` turns it off); scraping it needs a policy grant.

#### remove-wif-apikey

tailworks now mints node keys on Tailscale with an OAuth client only. The
`apikey` and `wif` (workload identity federation) mint modes are removed
(ADR-042). The Headscale profile is unchanged: it still
mints with a Headscale API key.

Removed: `tw up --wif`, `--wif-client-id`, `--wif-lifecycle-client-id`,
`--issuer-authkey-file`, `--login-timeout`, and `--api-key-file` outside
`--control=headscale`; `tw tenant set --wif-client-id` and
`--wif-lifecycle-client-id`; `tw doctor --tailnet/--api-key-file`; mgmt's
OIDC issuer (`tw-mgmt -issuer-url`, `-issuer-listen`, `-funnel`,
`-issuer-tsnet-*`, and the discovery and JWKS endpoints);
`POST /v1/tenants/{id}/wif-check`; the tenant fields `wifClientID`,
`wifLifecycleClientID` and `wif`; `tw-netd -mint-api-key-file` (now
`-mint-oauth-client-file`). New: `tw tenant add --oauth-client-file`,
`tw tenant set --oauth-client-file`, and the error code
`mint_mode_removed`.

Operator action: if `tw doctor` fails its `mint_mode` row, or `tw up`
says `mint_mode_removed`, the install mints with an API key or WIF. Create
an OAuth client (docs/INSTALL.md, "The OAuth client"), then run
`tw up --oauth-client-file <file>`. This keeps the tenant, its deployments
and mgmt's node. Do the same for each added tenant with
`tw tenant set <tenant> --oauth-client-file <file>`. Then revoke the old
API key, or delete the WIF trust credentials, the `tw-issuer` machine and
the `tag:tw-issuer` policy entries. Running nodes keep serving until then,
but nothing new can be minted.

#### rename-twd-to-tailworks-86

twd is now **tailworks** (issue #86). The project, the repo
(`github.com/rosskukulinski/tailworks`), the Go module, the npm packages
(`@tailworks/tailnet`, `@tailworks/node`, `@tailworks/mcp`,
`npm create tailworks`), the install root (`~/.tailworks`), the per-app
config (`tailworks.jsonc`, top-level key `"tw"`) and the release tarballs
(`tailworks-<version>-<os>-<arch>.tar.gz`) use the long name. The command is
`tw` (`install.sh` also links `tailworks` → `tw`), and everything else uses
the short name: the daemons (`tw-mgmt`, `tw-hostd`, `tw-netd`,
`tw-vmhelper`, `tw-vz`, `tw-guestd`), env vars (`TW_*`), tags (`tag:tw`,
`tag:tw-mgmt`, `tag:tw-host`, `tag:tw-public`, `tag:tw-wl-*`), the Service
`svc:tw-mgmt`, node hostnames (`tw-`), headers (`x-tw-*`, `Tw-Error`,
`Tw-Actor`, `Tw-MCP-Tools`), metrics (`tw_*`), the launchd label
`dev.tailworks.up` and the systemd units `tw.service` and
`tw-vmhelper.service`. Peer capabilities move from `twd.dev/cap/*` to
`github.com/rosskukulinski/tailworks/cap/*`.

There is no upgrade path from twd 0.x: nothing reads `~/.twd`,
`twd.jsonc`, the old env vars, tags or headers.

Operator action: tear down and reinstall. On each machine, run
`twd down --purge --service`, remove any hand-made agents
(`dev.twd.hostd`, `twd-vmhelper.service`) and delete `~/.twd`. In the
admin console, remove the `tag:twd*` devices, then the `tag:twd*` tag
owners, `svc:twd-mgmt` and the `twd.dev/cap/*` grants; revoke the OAuth
client and create one scoped to `tag:tw`. Rename each app's `twd.jsonc` to
`tailworks.jsonc` (key `"tw"`) and its `@twd/*` imports to
`@tailworks/*`. Then install with `get.sh` and run `tw doctor`.

### Security

#### audit-chain-flood-issue-68

The host audit chain survives a flood (red-team H03, #68). Before, a flood
of tenant `audit()` notes or of public requests to unlisted paths, while
mgmt was slow or unreachable, made hostd drop the oldest queued records.
Those records were already chained, so mgmt refused every later batch and
the host's chain stayed broken for good. Now hostd never drops a chained
record: host records spill to `<data-dir>/audit-spill.jsonl` once 10 000
wait in memory, and are flushed in order, in batches. Records that may be
shed are refused before they are chained and counted in a new in-chain
`audit_dropped` record, so the chain still verifies and the gap shows in
`tw audit`. Those records are tenant notes over a per-object rate (10/s,
burst 200) or sent while the queue is backed up, and `public_request`
records once the spill reaches 256 MiB. Public `404 not_public` and
`400 bad_request` refusals are no longer one `public_request` record each.
They are counted in the per-minute `public_rejected` summary
(`notPublic`, `badRequest`).

`audit_dropped` is a new `AuditKind`. An older mgmt stores it like any host
record.

#### explain-tailnet-multi-tenancy-team-workloads

Several teams on one tailnet (ADR-043, docs/teams.md).

- Tenant admins: grant a team `github.com/rosskukulinski/tailworks/cap/tenant-admin` on `tag:tw-mgmt`
  with values like `{"tenants": ["tn_example-pay"], "actions": ["read",
  "deploy", "kill"]}`. The actions are `read`, `deploy`, `kill`, `secrets`
  and `data`.
  - The team can `tw link`, deploy, list, read logs and audit, and kill in
    those tenants, through the CLI, the API, the registry and the admin
    console.
  - An `"mcp"` entry admits tailworks's MCP server for those tenants, and an
    `"approve"` entry makes the team an approver there only.
  - Hosts, tenant settings, releases and upgrades stay with admins.
  - Refusals are `403 tenant_forbidden` with the grant to add; another
    tenant's deployment or object is `404`.
- Owner tags and name prefixes: `tw tenant add <tailnet> --owner-tag
  tag:tw-t-<team> --name-prefix <p>` adds a second team's tenant to a
  tailnet. Each tenant on a shared tailnet must have its own owner tag
  (`409 shared_owner_tag`), and the OAuth client scoped to it can't mint
  another team's tags. Its tailnet names get the prefix (`<p>-…`,
  `svc:<p>-…`).
- `tw policy` and `tw deploy` warn about grants to `tag:tw-mgmt` that
  don't do what they look like (`accessWarnings`), and about tags another
  team owns (`tagOwnerProblems`).

Fix: a tailnet user holding only `github.com/rosskukulinski/tailworks/cap/approve` could push and
pull every tenant's images in mgmt's registry. The registry now admits only
admins, hosts and tenant admins.

Operator action: none for a tenant alone on its tailnet. To add a second
team's tenant to a tailnet, first move the existing tenant to its own owner
tag (`tw tenant set <tenant> --owner-tag … --oauth-client-file …`). Don't
scope a team by adding values to `github.com/rosskukulinski/tailworks/cap/admin`: older mgmts ignore
them and treat the holder as a full admin.

#### prelaunch-100-security-model

`tw status` and `GET /v1/status` no longer report Node-tier egress as `enforced` on a Linux host whose Landlock ABI is below 4 (kernels before 6.7, such as Ubuntu 22.04's 5.15). Landlock can't restrict TCP there, so egress is now reported as `unenforced`, as on macOS. netd now strips client copies of every `Tailscale-*` header and the underscore spellings `X_TW_*` and `tw_*` by prefix, not only a list of exact names. docs/security-model.md now lists what the process-tier sandbox confines on each platform and Landlock ABI, which hosts may be shared between tenants, and whom a tenant trusts (host operator, mgmt operator, tailnet admin) (#100).

#### prelaunch-105-host-allowlist

tw-mgmt now refuses tailnet requests whose `Host` header is not one of its own names (its MagicDNS FQDN or short name, `-tsnet-hostname`, `-tsnet-service`) or an IP literal, with the new error `421 misdirected_request`. This closes a DNS-rebinding hole: before, a web page on an attacker's domain rebound to mgmt's tailnet IP was same-origin with mgmt's plain-HTTP `:80` listener and could read `/v1` and post admin UI forms with the admin's identity. The `tw` CLI, hosts and the admin UI address mgmt by those names or its IP and are unaffected. The admin UI's `Origin` check is now tied to the same allowlist.

Operator action: if you reach tw-mgmt through a CNAME or another DNS name of your own, use its tailnet name or IP instead. If you renamed the mgmt node, restart tw-mgmt so it learns the new name.

#### prelaunch-98-upgrade-sig

`tw upgrade` on a `tw up` machine now checks the release signature. It extracts the tarball with the hardened extractor tw-hostd uses, then checks its `SHA256SUMS.sig` against the release keys built into `tw` (or `TW_RELEASE_SIGNERS`) with the same verifier as tw-hostd's self-upgrade, before anything in the release runs. Before, it only compared the tarball with a `SHA256SUMS` downloaded from the same place, and `--from <dir>` checked nothing, so a tampered tarball's own `install.sh` would have run. An unsigned release is refused with `release_unsigned` and a badly signed one with `release_bad_signature`, on `--plan` too and for `--from`. `tw upgrade --allow-unsigned` (or `TW_ALLOW_UNSIGNED=1`) installs a build you made yourself, with a warning in the plan. `tw upgrade <version>` also refuses a download whose release is a different version (#98).

#### public-conn-limit-issue-69

One client can no longer fill a workload's public (Funnel) connections and lock everyone else out. The public listener now caps connections per client address (`public.limits.maxConnsPerIp`, default 32; an IPv6 client counts per /64), gives a new connection 5 seconds to send its first request, and closes upgraded (WebSocket) connections after `public.limits.upgradeLifetimeSeconds` (default 3600). Refused connections are counted in the per-minute `public_rejected` audit summary (`ipConnsRefused`) and in the new `tw.public.rejected` metric (#69).

Operator action: WebSocket clients of a public workload must reconnect when the lifetime ends; raise `upgradeLifetimeSeconds` or `maxConnsPerIp` in `tailworks.jsonc` if your users need longer sessions or share one address. A host on this version keeps the new defaults even while mgmt is older.

#### public-name-claim-issue-70

Public ingress: a public name now has one owner per tailnet (red-team
H10). The first tenant to deploy `"public"` routes under a workload name
owns `https://<name>.<tailnet>.ts.net/` on that tailnet, across undeploys,
redeploys and kills, until it releases the name. Another tenant on the same
tailnet that declares `"public"` under that name is refused with
`409 public_name_owned`, at deploy, at `--dry-run`, and when its host asks
for the public node. Before this, a second tenant could take the name after
a kill and redeploy and receive the first tenant's public traffic, such as
signed webhooks.

New API: `GET /v1/tenants/{id}/public-names` lists a tenant's names, and
`DELETE /v1/tenants/{id}/public-names/{name}` releases one once nothing
serves it (`409 public_name_in_use` otherwise). Deleting a tenant releases
its names. New audit kinds: `public_name_claim`, `public_name_release`.

Operator action: none. The store migration adds the `public_names` table.
Names already served before the upgrade are claimed for the tenant serving
them the first time anyone deploys or recreates them, so the upgrade can't
hand a name to another tenant. If several tenants share a tailnet, give
them all the same `tailnet` name (its MagicDNS suffix), because ownership is
scoped by that name.

#### release-signing-issue-71

Releases are signed. Each release's `SHA256SUMS`, and each tarball's, gets a `SHA256SUMS.sig`: an SSH signature (`ssh-keygen -Y`) by a tailworks release key that is pinned in `scripts/get.sh`, `install.sh` and the tailworks binaries. `get.sh` checks the signature before it trusts the checksums, and `install.sh` checks it before it installs. tw-hostd's self-upgrade checks it in Go against the keys built into the running binary, so a compromised tw-mgmt can no longer push a release of its own. An unsigned or badly signed release is refused. `install.sh --allow-unsigned` (or `TW_ALLOW_UNSIGNED=1`) installs a build you made yourself, and local builds (`x.y.z-<commit>`) install with a warning. `get.sh` refuses an unsigned release whatever its tag (no unsigned release was ever published). tw-hostd also checks that a release it is ordered to install is that version (`VERSION`), and extracts tarballs so that no entry can write or link outside the extract directory. To check a release by hand, see INSTALL.md, "Verify a release" (#71).

Operator action: a host that self-upgrades now refuses unsigned releases. Until a release key is pinned (docs/RELEASING.md, "Signing"), upgrade hosts by hand.

#### review-fixes

Security fixes from review. `tw up` runs as a single process by default (mgmt with the host agent embedded; `--separate-host` keeps the old layout), and tw-mgmt serves an admin UI at `/ui/`.

### Upgrade actions

#### benchmark-dx-infra-vs-cloudflare-workerd-vercel

`tw dev` prints each request with its `console.*` lines and the stack of any uncaught exception (`--json`: a new `request` event), and picks up edits within about 0.2 s. An unknown command suggests the nearest one (`tw tail` → `tw logs`), `--help` shows each flag's type, and `tw ls` shows why a deployment failed. `tw init` names `package.json` after the app and adds `npm run dev`. The admin console and `tw audit` render audit records the same way (no raw JSON); the approvals page has one comment box with Approve and Reject buttons. `tw docs search` ranks the guides above the API contract and the ADRs.

#### cli-ergonomics-issue-46

`tw completion bash|zsh|fish` prints a tab-completion script for every command, subcommand (`kv key put`, `d1 migrations apply`) and flag, generated from the CLI's own command table. `tw whoami [--json]` shows who the CLI acts as (your tailnet login through `tw link`, or the local operator), the mgmt it talks to, the tenant, and what that identity may do: admin, approve and the MCP tools. `GET /v1/whoami` adds `caps`, `approver` and `mcpTools` for it. `tw help` groups the commands (Set up · Develop · Deploy · Data · Observe · Operate) with one short line each; `tw help --all` prints every usage line. `tw version --check` compares with the latest GitHub release, prints `tw upgrade`, and says whether the running `tw up` needs a restart; an interactive `tw` prints a newer-release notice at most once a day (off with `--json`, `CI`, or `TW_NO_UPDATE_CHECK=1`). From a source checkout, `tw doctor` and a `build_failed` for an unresolved `@tailworks/*` import point at `make deps`.

#### delete-confirm-issue-72

Every command that deletes data or a tenant's resources now asks first:
`tw d1 delete`, `tw kv namespace delete`, `tw queues rm`,
`tw queues purge`, `tw r2 bucket rm`, `tw tenant rm` and `tw host rm`.
On a terminal it says what will be lost and asks you to type the name.
Without a terminal (a script, a coding agent, `--json`) it refuses with
`confirmation_required` and does nothing; add `--yes` to go ahead.
`tw d1 delete` without `--yes` now prompts on a terminal, and its refusal
code is `confirmation_required` (it was `bad_request`).

Operator action: scripts that run these commands need `--yes`.

#### deploy-history-rollback-issue-45

`tw deployments <workload>` lists a workload's deployment history, newest
first: id, created, who deployed, bundle SHA-256, status, error and host.
`tw rollback <workload> [<deployment>]` redeploys an earlier deployment's
stored bundle as a new deployment, through the same path as `tw deploy`
(placement, lease epoch, host fencing, preflight); with no ID it goes back
to the previous deployment that ran. It is audited as `kind: rollback`. A
rollback changes code and configuration only: Durable Object storage, D1
(migrations are forward-only), KV, R2 and queues keep their data, and
secrets are the workload's current ones (ADR-046).

mgmt now keeps the bundles of each workload's newest 10 deployments and
prunes older ones, keeping their record and hash (tw-mgmt
`-bundle-retention`, `-1` keeps every bundle). New API:
`GET /v1/tenants/{id}/workloads/{workload}/deployments` and
`POST /v1/tenants/{id}/workloads/{workload}/rollbacks`.

Operator action: none. The store migration adds columns to `deployments`.
The first deploy of each workload after the upgrade prunes that workload's
bundles beyond the newest 10; pass `-bundle-retention -1` to tw-mgmt
beforehand to keep them all.

#### observability-logs-metrics-traces-20

`tw logs <workload>` now prints one structured line per request, with filters (`--errors`, `--status`, `--trace`, …) and `--json` request records. Pass `--console` for the app's raw output, which used to be the default. tailworks also gains Prometheus `/metrics` and OTLP export of logs, metrics and traces (`tw telemetry`).

Operator action: scripts that read `tw logs` output need `--console`. tw-hostd and tw-mgmt now serve `/metrics` on port 9464 of their tailnet node by default (`-metrics-port 0` turns it off); scraping it needs a policy grant.

#### prelaunch-104-update-check

`tw init` and `tw dev` no longer run the once-a-day update check, so they make no outbound request (before, they could ask `api.github.com` for the latest release after they finished). `tw version --json` adds `updateCheck`: whether this tw runs the check (a release build without `CI` or `TW_NO_UPDATE_CHECK` set). The README ("What tw sends") and `docs/security-model.md` ("Telemetry and the update check") now say what the check sends, when it runs and how to turn it off; tailworks has no other telemetry.

#### prelaunch-105-host-allowlist

tw-mgmt now refuses tailnet requests whose `Host` header is not one of its own names (its MagicDNS FQDN or short name, `-tsnet-hostname`, `-tsnet-service`) or an IP literal, with the new error `421 misdirected_request`. This closes a DNS-rebinding hole: before, a web page on an attacker's domain rebound to mgmt's tailnet IP was same-origin with mgmt's plain-HTTP `:80` listener and could read `/v1` and post admin UI forms with the admin's identity. The `tw` CLI, hosts and the admin UI address mgmt by those names or its IP and are unaffected. The admin UI's `Origin` check is now tied to the same allowlist.

Operator action: if you reach tw-mgmt through a CNAME or another DNS name of your own, use its tailnet name or IP instead. If you renamed the mgmt node, restart tw-mgmt so it learns the new name.

#### public-conn-limit-issue-69

One client can no longer fill a workload's public (Funnel) connections and lock everyone else out. The public listener now caps connections per client address (`public.limits.maxConnsPerIp`, default 32; an IPv6 client counts per /64), gives a new connection 5 seconds to send its first request, and closes upgraded (WebSocket) connections after `public.limits.upgradeLifetimeSeconds` (default 3600). Refused connections are counted in the per-minute `public_rejected` audit summary (`ipConnsRefused`) and in the new `tw.public.rejected` metric (#69).

Operator action: WebSocket clients of a public workload must reconnect when the lifetime ends; raise `upgradeLifetimeSeconds` or `maxConnsPerIp` in `tailworks.jsonc` if your users need longer sessions or share one address. A host on this version keeps the new defaults even while mgmt is older.

#### release-signing-issue-71

Releases are signed. Each release's `SHA256SUMS`, and each tarball's, gets a `SHA256SUMS.sig`: an SSH signature (`ssh-keygen -Y`) by a tailworks release key that is pinned in `scripts/get.sh`, `install.sh` and the tailworks binaries. `get.sh` checks the signature before it trusts the checksums, and `install.sh` checks it before it installs. tw-hostd's self-upgrade checks it in Go against the keys built into the running binary, so a compromised tw-mgmt can no longer push a release of its own. An unsigned or badly signed release is refused. `install.sh --allow-unsigned` (or `TW_ALLOW_UNSIGNED=1`) installs a build you made yourself, and local builds (`x.y.z-<commit>`) install with a warning. `get.sh` refuses an unsigned release whatever its tag (no unsigned release was ever published). tw-hostd also checks that a release it is ordered to install is that version (`VERSION`), and extracts tarballs so that no entry can write or link outside the extract directory. To check a release by hand, see INSTALL.md, "Verify a release" (#71).

Operator action: a host that self-upgrades now refuses unsigned releases. Until a release key is pinned (docs/RELEASING.md, "Signing"), upgrade hosts by hand.

#### remove-wif-apikey

tailworks now mints node keys on Tailscale with an OAuth client only. The
`apikey` and `wif` (workload identity federation) mint modes are removed
(ADR-042). The Headscale profile is unchanged: it still
mints with a Headscale API key.

Removed: `tw up --wif`, `--wif-client-id`, `--wif-lifecycle-client-id`,
`--issuer-authkey-file`, `--login-timeout`, and `--api-key-file` outside
`--control=headscale`; `tw tenant set --wif-client-id` and
`--wif-lifecycle-client-id`; `tw doctor --tailnet/--api-key-file`; mgmt's
OIDC issuer (`tw-mgmt -issuer-url`, `-issuer-listen`, `-funnel`,
`-issuer-tsnet-*`, and the discovery and JWKS endpoints);
`POST /v1/tenants/{id}/wif-check`; the tenant fields `wifClientID`,
`wifLifecycleClientID` and `wif`; `tw-netd -mint-api-key-file` (now
`-mint-oauth-client-file`). New: `tw tenant add --oauth-client-file`,
`tw tenant set --oauth-client-file`, and the error code
`mint_mode_removed`.

Operator action: if `tw doctor` fails its `mint_mode` row, or `tw up`
says `mint_mode_removed`, the install mints with an API key or WIF. Create
an OAuth client (docs/INSTALL.md, "The OAuth client"), then run
`tw up --oauth-client-file <file>`. This keeps the tenant, its deployments
and mgmt's node. Do the same for each added tenant with
`tw tenant set <tenant> --oauth-client-file <file>`. Then revoke the old
API key, or delete the WIF trust credentials, the `tw-issuer` machine and
the `tag:tw-issuer` policy entries. Running nodes keep serving until then,
but nothing new can be minted.

#### rename-twd-to-tailworks-86

twd is now **tailworks** (issue #86). The project, the repo
(`github.com/rosskukulinski/tailworks`), the Go module, the npm packages
(`@tailworks/tailnet`, `@tailworks/node`, `@tailworks/mcp`,
`npm create tailworks`), the install root (`~/.tailworks`), the per-app
config (`tailworks.jsonc`, top-level key `"tw"`) and the release tarballs
(`tailworks-<version>-<os>-<arch>.tar.gz`) use the long name. The command is
`tw` (`install.sh` also links `tailworks` → `tw`), and everything else uses
the short name: the daemons (`tw-mgmt`, `tw-hostd`, `tw-netd`,
`tw-vmhelper`, `tw-vz`, `tw-guestd`), env vars (`TW_*`), tags (`tag:tw`,
`tag:tw-mgmt`, `tag:tw-host`, `tag:tw-public`, `tag:tw-wl-*`), the Service
`svc:tw-mgmt`, node hostnames (`tw-`), headers (`x-tw-*`, `Tw-Error`,
`Tw-Actor`, `Tw-MCP-Tools`), metrics (`tw_*`), the launchd label
`dev.tailworks.up` and the systemd units `tw.service` and
`tw-vmhelper.service`. Peer capabilities move from `twd.dev/cap/*` to
`github.com/rosskukulinski/tailworks/cap/*`.

There is no upgrade path from twd 0.x: nothing reads `~/.twd`,
`twd.jsonc`, the old env vars, tags or headers.

Operator action: tear down and reinstall. On each machine, run
`twd down --purge --service`, remove any hand-made agents
(`dev.twd.hostd`, `twd-vmhelper.service`) and delete `~/.twd`. In the
admin console, remove the `tag:twd*` devices, then the `tag:twd*` tag
owners, `svc:twd-mgmt` and the `twd.dev/cap/*` grants; revoke the OAuth
client and create one scoped to `tag:tw`. Rename each app's `twd.jsonc` to
`tailworks.jsonc` (key `"tw"`) and its `@twd/*` imports to
`@tailworks/*`. Then install with `get.sh` and run `tw doctor`.

#### upgrade-prefix-health-issue-63

`tw upgrade` on a `tw up` machine now replaces the install that runs the state dir (the binary the service or the running supervisor was started from, or the state dir itself), not whichever directory the `tw` binary happens to live in. Running it from an extracted release, as the first upgrade from 0.1.0 needs, used to plan against the extracted directory; it now refuses with `prefix_mismatch` unless `--prefix` names the install. docs/upgrading.md covers the first upgrade.

The health check after the restart now only waits for deployments that were active before the upgrade. One that had already failed no longer rolls a good upgrade back; `--plan` and the start of the run warn about it, and the result lists it (`notActiveBefore` in `--json`) (#63).

#### workerd-restart-issue-43

A workerd that crashes after its deployment has served is now restarted until it comes back. hostd retries with exponential backoff (200 ms doubling to 5 min) and never gives up. Before, six quick exits marked the deployment `failed` for good. Before each restart hostd kills the old workerd's process group and waits for it to empty. The stale ingress socket is then removed, so a restart no longer fails with `bind(): Address already in use`. hostd also no longer misses an exit when a child process still holds workerd's log. From the second exit in a row the deployment reports a new status, `crashloop`, and its error gives the attempt count, the next delay and the last log lines. `tw ls`, `--json`, the console and the API show this status. The deployment goes back to `active` by itself once workerd answers again. `tw deploy` stops waiting with `deploy_crashloop` when the deployment enters a crash loop. A deploy whose workerd never becomes healthy (a bad bundle or config) still ends `failed` within a few seconds.

Operator action: clients that match on deployment status should treat `crashloop` as "assigned here, not serving right now". A deployment left `failed` by this bug on an older host needs one `tw deploy` after the upgrade.

#### workflows-approvals

Cloudflare **Workflows** (wrangler `workflows`) run on workerd's built-in engine, and `step.waitForApproval` is decided by tailnet identities holding `github.com/rosskukulinski/tailworks/cap/approve` (`tw approvals`, `tw approve`; ADR-040).

Operator action: workerd moves to 1.20261114.1.

### Features

#### agent-first-dx-issue-25

Coding agents can drive tailworks: `tw agent setup` installs skills, `--json` output is a stable, documented contract (docs/cli-json.md, `schema/cli.schema.json`), errors carry `hint` and `doc_url`, `tw docs` searches the docs offline, and tw-mgmt serves an MCP server at `/mcp` (ADR-035).

#### app-testing-issue-47

Testing tailworks apps (docs/testing.md). `@tailworks/tailnet/testing` adds
`withCaller` / `withPublic` and a fake `ctx.tailnet` for unit tests, in Node
or under `@cloudflare/vitest-plugin`, which runs tailworks apps' Worker and Durable
Object logic as on Cloudflare. `tw dev --caller <name>[=<tag>,…]` adds extra
dev identities, each with its own local URL, listed as `callers` in the
`ready` event and in `tw dev --once --json`; `@tailworks/tailnet/testing/dev`
(`startDev`) runs an app under `tw dev` for black-box tests. Every template
now has a test and an `npm test` script. `tw dev` no longer misses an edit
made right after its `ready` event.

#### approver-ux-issue-50

Approvers no longer need a tenant ID, and they hear about waiting approvals
(issue #50).

- `GET /v1/whoami` now returns `tailnet` (the caller's own), `tenants` (the
  tenants on that tailnet; every tenant for the local operator) and
  `approveGrants` (the caller's `github.com/rosskukulinski/tailworks/cap/approve` grants). The admin
  UI's approvals page and `tw approvals` / `tw approve` from a linked
  machine default to those tenants; the page hides the tenant box when
  there is exactly one.
- `tw notify set --webhook -` sets a tenant webhook (stored in custody;
  only its origin is ever shown). When a Workflow starts waiting for an
  approval, mgmt POSTs a JSON `approval_requested` event with a deep link
  to the request's row (`/ui/approvals?tenant=…#<instance>`); Slack-style
  incoming webhooks show its `text`. New API: `GET/PUT/DELETE
  /v1/tenants/{id}/notifications`, `POST …/notifications/test`; new audit
  kinds `notification_put`, `notification_delete`, `notification_failed`,
  `notification_test`.
- `GET /v1/audit?order=desc` lists newest first. The console's audit page
  uses it and combines tenant, event, caller, object, trace and app
  filters; a new **Objects** page filters by tenant, app, status, tag and
  acting-for, with paging; every activity list is newest first.
- The approvals page matches the rest of the console: card filter bar,
  facts as a definition list, an anchor per row, and "What you may decide".
- Browsers on public (Funnel) routes get a minimal HTML error page (status,
  code, docs link, nothing about the request) instead of JSON when they ask
  for `text/html`. JSON stays the default.
- `tw dev` serves a read-only data console on `127.0.0.1` (press `e`, or
  open the printed `console on …` URL): Workers KV namespaces, keys and
  values, and D1 tables and rows of the run. `--console-port <port>` picks
  the port (default: a free one); `--console-port -1` turns it off. With
  `--json`, a `console` event gives its URL.

#### benchmark-dx-infra-vs-cloudflare-workerd-vercel

`tw dev` prints each request with its `console.*` lines and the stack of any uncaught exception (`--json`: a new `request` event), and picks up edits within about 0.2 s. An unknown command suggests the nearest one (`tw tail` → `tw logs`), `--help` shows each flag's type, and `tw ls` shows why a deployment failed. `tw init` names `package.json` after the app and adds `npm run dev`. The admin console and `tw audit` render audit records the same way (no raw JSON); the approvals page has one comment box with Approve and Reject buttons. `tw docs search` ranks the guides above the API contract and the ADRs.

#### cli-ergonomics-issue-46

`tw completion bash|zsh|fish` prints a tab-completion script for every command, subcommand (`kv key put`, `d1 migrations apply`) and flag, generated from the CLI's own command table. `tw whoami [--json]` shows who the CLI acts as (your tailnet login through `tw link`, or the local operator), the mgmt it talks to, the tenant, and what that identity may do: admin, approve and the MCP tools. `GET /v1/whoami` adds `caps`, `approver` and `mcpTools` for it. `tw help` groups the commands (Set up · Develop · Deploy · Data · Observe · Operate) with one short line each; `tw help --all` prints every usage line. `tw version --check` compares with the latest GitHub release, prints `tw upgrade`, and says whether the running `tw up` needs a restart; an interactive `tw` prints a newer-release notice at most once a day (off with `--json`, `CI`, or `TW_NO_UPDATE_CHECK=1`). From a source checkout, `tw doctor` and a `build_failed` for an unresolved `@tailworks/*` import point at `make deps`.

#### critique-developer-experience-admin-deployers

Worker secrets (`tw secret`, ADR-034), `tw logs` from a linked machine, and many developer-experience fixes.

#### d1-databases

**D1** databases (wrangler `d1_databases`) with wrangler-layout migrations: `tw d1` creates, queries, exports and migrates them (ADR-038).

#### deploy-history-rollback-issue-45

`tw deployments <workload>` lists a workload's deployment history, newest
first: id, created, who deployed, bundle SHA-256, status, error and host.
`tw rollback <workload> [<deployment>]` redeploys an earlier deployment's
stored bundle as a new deployment, through the same path as `tw deploy`
(placement, lease epoch, host fencing, preflight); with no ID it goes back
to the previous deployment that ran. It is audited as `kind: rollback`. A
rollback changes code and configuration only: Durable Object storage, D1
(migrations are forward-only), KV, R2 and queues keep their data, and
secrets are the workload's current ones (ADR-046).

mgmt now keeps the bundles of each workload's newest 10 deployments and
prunes older ones, keeping their record and hash (tw-mgmt
`-bundle-retention`, `-1` keeps every bundle). New API:
`GET /v1/tenants/{id}/workloads/{workload}/deployments` and
`POST /v1/tenants/{id}/workloads/{workload}/rollbacks`.

Operator action: none. The store migration adds columns to `deployments`.
The first deploy of each workload after the upgrade prunes that workload's
bundles beyond the newest 10; pass `-bundle-retention -1` to tw-mgmt
beforehand to keep them all.

#### deploy-plan-issue-73

`tw policy [dir]` prints everything an app needs in the tailnet policy, as
one snippet, before it is deployed. It runs the same check as `tw deploy`'s
preflight and deploys nothing. The snippet holds the missing `tagOwners`, a
grant for each `tailnet.connects`, the Tailscale Service auto-approval and
the public-ingress `nodeAttrs`, plus the grant that lets people call the app
(which tailworks can't check). It exits `acl_denied` while a checked part is
missing, so CI can run it before a deploy. `tw init` and the README's first
deploy now use it, so a first deploy takes one policy edit. With `--json`
the result is `$defs/policy`.

#### design-component-upgrade-release-process

You can now plan, check and undo upgrades (ADR-041).

- **Versions everywhere.**
  - Every binary carries the release version (`--version`).
  - Hosts report their version, protocols and features to mgmt, and mgmt
    replicas record their own versions.
  - `/v1/status` shows every version running in the fleet.
- **Skew policy.** A host may run one release line behind mgmt, but never
  ahead of it.
  - mgmt refuses a host outside that window with `version_skew`, and places
    nothing new on it.
  - The CLI warns you when it is too old or too new for mgmt.
- **Numbered mgmt migrations.**
  - The store records each migration it applies in `schema_migrations`.
  - A binary older than the store's minimum version refuses to start, so a
    downgrade can't corrupt the store.
  - `tw-mgmt migrate --check` lists the pending migrations.
- **Feature-gated placement.** A deployment that uses KV, R2 or D1 goes
  only to hosts that advertise that feature. If no host does, the deploy
  fails with `feature_unavailable`.
- **Host cordon and drain.** `tw host cordon`, `uncordon` and `drain`
  take a host out of placement and move its workloads off it before
  maintenance.
- **`tw upgrade`.**
  - It plans the upgrade, then backs up the store and custody together.
  - It installs and restarts the new release, then health-checks it.
  - It rolls back automatically if the health check fails.
  - `install.sh` keeps the previous install as `bin.prev` and `share.prev`,
    and `install.sh --rollback` restores it.
- **Release catalog.** tw-mgmt embeds the notes and upgrade facts of every
  release up to its own. `tw release import` adds a newer one, so
  `tw upgrade --plan` works offline.
- **Upgrade runs.**
  - mgmt drives a fleet upgrade host by host, starting with a canary and
    health-checking each host before the next.
  - The run keeps going if the CLI disconnects: it is stored in mgmt and
    driven by whichever replica holds its lease.
  - A host started with `tw-hostd -self-upgrade`, under a service manager,
    downloads the release tarball from mgmt, installs it and restarts.
    Other hosts show an operator step, and the run waits for them.
  - `tw upgrade status`, `pause`, `resume` and `abort` control the run.
- **Versioned data formats.** `objects.json`, node `object.json`,
  `tw.json` and the R2 index entries now carry a version. A `tw` reads older
  formats and refuses newer ones.

Operator action: none for a homelab. For a fleet, upgrade tw-mgmt before
any host. Hosts that predate version reporting count as 0.1.x, so they stay
within the window of a 0.2 tw-mgmt. See docs/upgrading.md.

#### docs-product-issue-51

Docs: runnable recipes (`docs/recipes.md`: internet APIs and LLMs through a tailnet gateway, a Durable Object per user authorized by `getCaller`, a signed public webhook, cron into KV), a CLI reference generated from every command's `--help` (`docs/cli.md`, found by `tw docs search`), a limits page with the code behind every limit (`docs/limits.md`), a README in every template, a one-page security model (`docs/security-model.md`) and a private disclosure process (`SECURITY.md`), and a user-facing `CHANGELOG.md` rendered from the release catalog. `tw docs search` now finds the README's quick start, the changelog and the security policy (`tw docs show ../README.md`).

#### implement-adr-15-head-scale

tailworks runs on a self-hosted **Headscale** control plane (ADR-015): `tw up --control=headscale` and `tw tenant add --control=headscale`. It needs Headscale v0.29 or later. There is no Funnel (public routes) and there are no Tailscale Services there; see docs/headscale.md.

#### implement-do-lease-locks-issue-26

Distributed locks and leader election on Durable Object leases: measured guarantees in docs/locks.md, and a `lock` template whose fencing tokens carry the lease epoch.

#### implement-queues-issue-18

Cloudflare **Queues** (wrangler `queues`): producers, push consumers, retries and dead-letter queues, on a sealed, lease-fenced broker in tw-mgmt (`tw queues`; ADR-039).

#### npm-packages-types-issue-41

**Typed templates and `tw types`.** Every `tw init` template has a `tsconfig.json` and `@cloudflare/workers-types` and `typescript` dev dependencies, so `npm install && npx tsc --noEmit` passes and editors know `getCaller`, `Request`, `DurableObjectState` and `ctx.tailnet` (`@tailworks/tailnet` now declares `ctx.tailnet` on `DurableObjectState` and `ExecutionContext`). New `tw types`, like `wrangler types`, writes `worker-configuration.d.ts` with the app's `Env` (vars, Durable Object, KV, R2, D1, Queue and Workflow bindings, secret names from `.dev.vars`, `.dev.vars.example`, `secrets.required` or `--remote`); `tw types --check` fails with `types_stale` in CI. The `@tailworks/*` packages and `create-tailworks` are ready to publish to npm, and `npm create tailworks` runs `tw init` when tailworks is installed.

#### platform-stores

Platform stores: a SQLite Durable Object per store, backed by a fenced, encrypted journal in tw-mgmt, so a store survives restarts and moves between hosts. KV, D1, R2 and Queues build on it.

#### preview-deploys-issue-45

`tw deploy --preview` runs a bundle next to the workload instead of
replacing it, as the workload `<workload>--preview-<alias>` (the alias is
`--preview-alias`, or the start of the bundle's SHA-256). A preview has the
workload's tags and secrets, but its own lease, Durable Object storage and
KV, R2 and D1 stores, which start empty; it joins no Tailscale Service, has
no public routes and runs one replica. Bundles that bind queues can't be
previewed (queues are tenant-wide). `tw previews <workload>` lists the
running previews. `tw promote <workload> <alias>` deploys the preview's
bundle to the workload through the same path as `tw deploy` (lease epoch,
host fencing, preflight), audited as `kind: promote`, then undeploys the
preview (`--keep-preview` keeps it). The preview's data is not copied
(ADR-048).

New API: `POST /v1/deployments` `preview` and `previewAlias`,
`GET /v1/tenants/{id}/workloads/{workload}/previews` and
`POST /v1/tenants/{id}/workloads/{workload}/promotions`.

#### r2-bucket-binding-issue-16

**R2** buckets (wrangler `r2_buckets`): the index is a platform store, and the bytes go to a host `fs` or `s3` backend (`-r2-backend`; `tw r2`; ADR-036). Bytes on the `fs` backend stay on their host.

#### workers-kv-binding-issue-15

**Workers KV** (wrangler `kv_namespaces`): the KV API inside Workers and `tw kv` for operators. Read-your-writes on the namespace's host (ADR-037).

#### workflows-approvals

Cloudflare **Workflows** (wrangler `workflows`) run on workerd's built-in engine, and `step.waitForApproval` is decided by tailnet identities holding `github.com/rosskukulinski/tailworks/cap/approve` (`tw approvals`, `tw approve`; ADR-040).

Operator action: workerd moves to 1.20261114.1.

#### wrangler-cli-integration-issue-19

tailworks works with the wrangler CLI: `wrangler.toml`, `--env`, and apps bundled by wrangler (`--wrangler`, `--from-wrangler-out`); see docs/wrangler.md.

### Fixes

#### docs-first-deploy-issue-48

Docs for a first deploy. The README quick start now grants callers access to the workload (without that grant, the `curl` hangs on any tailnet whose policy isn't allow-all), and `tw deploy` prints that grant next to the tagOwners lines it prints for new tags. New pages: `docs/troubleshooting.md` (a first deploy that doesn't answer, `identity_pending`, tagOwners after renaming an app, `peer_not_visible`, a `failed` deployment), `docs/concepts.md` (a glossary) and `docs/install-testing.md` (the Linux support matrix and measured timings, moved out of `docs/INSTALL.md`). INSTALL's intro is shorter, and its isolation notes and `tw dev` section come after the install steps.

#### fix-linux-ci-tests-issue-75

Two netd fixes found while making the test suite pass on Linux.

- **Joins after a restart no longer hang.** A node whose saved key control
  had expired could stay in `NoState`, retrying its login, without ever
  reaching NeedsLogin. Its rejoin then never ended, and it held a join slot
  while it waited. A login error that persists during a rejoin now counts as
  a rejection, and the object is re-minted. Join slots are now handed out in
  the order objects were created.
- **The first call to a just-created object no longer takes up to 5 s.** An
  object that calls one created a moment ago now waits for the new node to
  answer a disco ping, not just for a path to it. Without this, the first
  WireGuard handshake could arrive before the new node knew the caller, and
  was retried only after 5 s.

#### fix-orphan-workerd-issue-44

`tw dev` no longer leaves workerd running and `/tmp/tw-dev-*` behind when it is killed with SIGKILL (an IDE, a coding agent or a CI timeout). A small watchdog stops its workerd and node processes and removes the dir however `tw dev` exits, and the next `tw dev` cleans up after any earlier run whose process is gone. Another `tw dev` that is still running is left alone. The hostd and netd test helpers do the same for their workerd processes (#44).

#### fix-web-ui-refresh-jitter-restyle

Admin UI: no more jitter on refresh, a more readable layout, and it uses only the public `/v1` API.

#### prelaunch-102-license-notices

Release tarballs now include the project's `LICENSE` and a `THIRD_PARTY_NOTICES` file. The notices cover workerd, the Go modules compiled into the binaries, the vendored JavaScript packages and, where a tarball includes the microVM guest, Firecracker, the Linux kernel and the guest image's Ubuntu packages. Tarballs with a microVM guest also include `share/tailworks/vm/KERNEL-SOURCE.md` and `ROOTFS-SOURCE.md`, which say where to get the corresponding source and include a written offer for it. The guest image now carries the Debian copyright files of the Ubuntu packages it takes files from (in `/usr/share/doc`), and its `manifest.json` lists those packages (#102).

#### prelaunch-104-update-check

`tw init` and `tw dev` no longer run the once-a-day update check, so they make no outbound request (before, they could ask `api.github.com` for the latest release after they finished). `tw version --json` adds `updateCheck`: whether this tw runs the check (a release build without `CI` or `TW_NO_UPDATE_CHECK` set). The README ("What tw sends") and `docs/security-model.md` ("Telemetry and the update check") now say what the check sends, when it runs and how to turn it off; tailworks has no other telemetry.

#### prelaunch-93-audit-chain

`tw audit` and audit verification no longer report an intact chain as
broken while records are being appended (#93). Verification read a chain's
records and its head in two separate queries, so a record appended between
them made the head look one record ahead and the chain failed with "chain
head mismatch" (`audit_unverified`). Both are now read in one read
transaction. Detection of real truncation and tampering is unchanged.

#### upgrade-prefix-health-issue-63

`tw upgrade` on a `tw up` machine now replaces the install that runs the state dir (the binary the service or the running supervisor was started from, or the state dir itself), not whichever directory the `tw` binary happens to live in. Running it from an extracted release, as the first upgrade from 0.1.0 needs, used to plan against the extracted directory; it now refuses with `prefix_mismatch` unless `--prefix` names the install. docs/upgrading.md covers the first upgrade.

The health check after the restart now only waits for deployments that were active before the upgrade. One that had already failed no longer rolls a good upgrade back; `--plan` and the start of the run warn about it, and the result lists it (`notActiveBefore` in `--json`) (#63).

#### workerd-restart-issue-43

A workerd that crashes after its deployment has served is now restarted until it comes back. hostd retries with exponential backoff (200 ms doubling to 5 min) and never gives up. Before, six quick exits marked the deployment `failed` for good. Before each restart hostd kills the old workerd's process group and waits for it to empty. The stale ingress socket is then removed, so a restart no longer fails with `bind(): Address already in use`. hostd also no longer misses an exit when a child process still holds workerd's log. From the second exit in a row the deployment reports a new status, `crashloop`, and its error gives the attempt count, the next delay and the last log lines. `tw ls`, `--json`, the console and the API show this status. The deployment goes back to `active` by itself once workerd answers again. `tw deploy` stops waiting with `deploy_crashloop` when the deployment enters a crash loop. A deploy whose workerd never becomes healthy (a bad bundle or config) still ends `failed` within a few seconds.

Operator action: clients that match on deployment status should treat `crashloop` as "assigned here, not serving right now". A deployment left `failed` by this bug on an older host needs one `tw deploy` after the upgrade.

## v0.1.0 (2026-11-15)

workerd 1.20261108.1.

### Features

#### initial

First release. It includes `twd up` (the all-in-one homelab mode),
`twd dev`, and twd-mgmt and twd-hostd on the process and microVM tiers,
running the pinned workerd.
