---
kind: security
upgrade: [protocol]
---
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
