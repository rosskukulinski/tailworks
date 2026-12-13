---
kind: fix
upgrade: []
---
Tailworks nodes are built from a released Tailscale client again: `go.mod`
pins `tailscale.com` to the v1.106.5 tag instead of `v1.107.0-pre`, a
snapshot of Tailscale's main branch (issue #917). The 1.106 release branch
was cut two commits before that snapshot, so the move trades two unreleased
main commits for the release line's fixes. From now on the pin follows
tagged releases only; each bump is its own PR, gated by the stock-client
check (`make e2e-mixed-client`) and the Headscale suite; and the stock
Tailscale client the Headscale tests and the demo run stays on the pin's
minor. The policy is in `docs/RELEASING.md`, "The tailscale.com dependency".
