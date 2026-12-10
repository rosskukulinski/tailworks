Last update: 2026-12-10 PT. Revert #737: tailscale.com back to v1.107.0-pre.

- #737 pinned tailscale.com to 5030108 because a stock 1.104.7 client
  couldn't connect to tailworks nodes on Headscale. That wasn't a
  tailworks or Tailscale version problem: Headscale v0.29.7 can't connect
  two stock clients of different minor versions either. With no tailworks
  involved, 1.104.7 ↔ 1.106.4 gets 100% packet loss (`tx 624 rx 0`), while
  1.106.4 ↔ 1.106.4 works (`rx 1676`, 0% loss). (#738)
- The pin also failed `make e2e-real` `kill_new_request_fails` twice in the
  v0.6.1 release run; v0.6.0 (v1.107.0-pre) passes it. v0.6.1 was not
  published.
- scripts/demo-headscale.sh pins the `laptop` client to v1.106.4 instead of
  `:stable` (Docker Hub's stable is still 1.104.7).
