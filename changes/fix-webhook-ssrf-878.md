---
kind: security
upgrade: [protocol]
---
Tenants' notification webhooks (`tw notify`) can no longer reach the
operator's network through mgmt (issue #878). A tenant admin picks the
webhook URL and `tw notify test` reports the outcome at once, so mgmt was
a proxy and a port scanner into the mgmt machine's LAN (RFC 1918, ULA),
its own interface addresses and its own API on its tailnet node; only
loopback and link-local addresses were refused. Now a webhook reaches a
public internet address over the host's network, or a tailnet node other
than mgmt's own over mgmt's node; everything else (loopback, private,
link-local, CGNAT and reserved ranges, the machine's own addresses) is
refused before any connection, on the address actually dialled, with the
same classifier as Workers' internet egress. A tailnet name is resolved by
mgmt's own node (tsnet's dial would otherwise fall back to host DNS and
the host's network). `tw notify test` and the audit record now say only
`refused by policy`, `unreachable` or the webhook's HTTP status; the
transport error is in mgmt's log. The REST API's description of the
policy is updated (no field changed).

Operator action: a webhook on your LAN or on the mgmt machine itself
(`http://192.168.1.20:8080/hook`, `http://127.0.0.1:…`) is no longer
delivered after the upgrade (`tw notify test` says `refused by policy`).
Allow its network once: `tw up --webhook-allow 192.168.1.0/24` (CIDRs or
addresses, comma-separated; saved in tw.json), or `tw-mgmt -webhook-allow`
for a separately run mgmt. Name a LAN notifier by IP or by a dotted name;
a one-label name is looked up as a tailnet name. Hosts added with `tw host
add` are unaffected.
