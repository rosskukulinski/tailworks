---
kind: security
upgrade: [config-default]
---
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
