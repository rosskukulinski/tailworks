---
kind: security
upgrade: [feature-string, config-default]
---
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
