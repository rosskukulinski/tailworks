---
kind: breaking
upgrade: []
---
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
