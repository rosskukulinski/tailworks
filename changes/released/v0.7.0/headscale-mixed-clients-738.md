---
kind: fix
upgrade: []
---
Known issue, now in docs/headscale.md: on Headscale v0.29.7, Tailscale
clients of different minor versions can't open connections to each other
(`tailscale ping` works, TCP doesn't). It's a Headscale bug and happens
without tailworks, but it means a 1.104 client can't reach tailworks nodes,
which are on the 1.106 line. On Headscale v0.29.7, run Tailscale 1.106 or
later on the machines that call your workloads. Tailscale tailnets aren't
affected.
