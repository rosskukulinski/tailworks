---
kind: fix
upgrade: []
---
On a Headscale tailnet, a stock Tailscale client (1.104) could see
tailworks' nodes and `tailscale ping` them, but its connections never got
an answer: the nodes never completed the WireGuard handshake. v0.6.0 was
built with `tailscale.com` v1.107.0-pre; tailworks is back on the pinned
main commit 5030108 (2026-11-07), on which the client reaches the nodes.
