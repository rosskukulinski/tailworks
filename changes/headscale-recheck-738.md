---
kind: fix
upgrade: []
---
Headscale v0.29.8 fixed the known issue where Tailscale clients of
different minor versions (for example 1.104 and 1.106) couldn't open
connections to each other, so a 1.104 client couldn't reach tailworks
nodes. tailworks is now tested against Headscale v0.29.9, and the
stock-client gate also runs a client from the previous Tailscale minor.

Operator action: on Headscale, upgrade to v0.29.8 or later if your
Tailscale clients are on different release lines. v0.29.7 still works when
every client calling your workloads runs 1.106 or later.
