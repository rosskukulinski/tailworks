Last update: 2026-12-10 PT. Revert tailscale.com to the pinned commit 5030108.

- Dependabot PR 190651cc (2026-12-07) bumped tailscale.com from the pinned
  main commit 5030108 to v1.107.0-pre, against the pin documented in go.mod
  and the "run e2e-placement and e2e-real first" note in dependabot.yml.
- Symptom: `make demo-test` fails at step 5. On the demo Headscale
  (v0.29.7), the `laptop` container (tailscale 1.104.7 and 1.104.2 both)
  sees the workload nodes and gets a direct `tailscale ping` pong, but HTTP
  to them times out; `tailscale status` shows `tx N rx 0` (no handshake
  answer). Fails the same at v0.6.0, at master before #732, and at master.
- With tailscale.com back on 503010831ecd, the same master passes: HTTP 200,
  `tx 10820 rx 10732`, and demo.sh completes.
- Not yet known: whether real (SaaS) tailnets are affected, and which
  upstream change causes it. `make e2e-headscale` passed on the bump because
  both ends there are tsnet built from the same tailscale.com.
