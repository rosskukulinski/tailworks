---
kind: security
upgrade: []
---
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
