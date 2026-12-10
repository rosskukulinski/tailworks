Last update: 2026-12-10 10:30 PT. Stock-client check in e2e-headscale, demo-test nightly (#738). Reworked after #756: one client of go.mod's tailscale.com minor.

# headscale-stock-client (#738 prevention)

## What's built
- `e2e/headscale/stockclient_test.go`: in `TestTwUp/single`, after the tsnet
  client's call, each of `StockClientImages` (stock `tailscale/tailscale`
  containers; today only v1.106.4; `TW_HS_CLIENT_IMAGES` overrides) joins the
  test's Headscale as an untagged user and GETs the workload with busybox
  wget. The workload must answer with that client's node ID and user as the
  verified caller. On timeout (90 s) the failure gives the client's
  `tailscale status` line for the node (`tx N rx 0`). Each client is a
  subtest. The client reaches Headscale over a per-client Docker network, by
  container name. Skipped for an external `TW_HEADSCALE_URL`.
- The image matches the minor of the tailscale.com in go.mod (or the stable
  release next to it, for a -pre). Headscale v0.29.7 can't connect nodes of
  different minors (two stock clients 1.104.7 and 1.106.4, with no tailworks,
  get 100% loss; root cause of #738 and #746). The image moves with
  tailscale.com and with `scripts/demo-headscale.sh`'s `CLIENT_IMAGE` (#756).
- `scripts/demo-headscale.sh`: Headscale and `laptop` share a Docker network
  (`tw-demo-hs-net`). The login server is `http://tw-demo-hs:8080` instead of
  `host.docker.internal`, which Linux runners don't have. #756's pinned client
  image is kept.
- `scripts/demo.sh`: no change here. #745 bounded `wait_for`.
- `.github/workflows/nightly.yml`: `demo-test` matrix entry (30 min).
- `.github/dependabot.yml`: the tailscale group's note lists
  `make e2e-headscale` (stock-client check) and `make demo-test`.

## Would it have caught #738?
Yes. Dependabot moved tailscale.com to v1.107.0-pre while the pinned client
would still have been the 1.104 one. On the current tree (tailscale.com
v1.107.0-pre), `TW_HS_CLIENT_IMAGES=tailscale/tailscale:v1.104.7` fails
`TestTwUp/single/stock-client-v1.104.7` with `tx 3120 rx 0`. A tailscale.com
bump that crosses a minor without moving the image fails the same way.

## Tests (after merging origin/master with #756)
- `make e2e-headscale`: PASS, all tests (stock-client-v1.106.4 included)
- `TW_HS_CLIENT_IMAGES=tailscale/tailscale:v1.104.7 go test -tags e2eheadscale -run TestTwUp/single ./e2e/headscale/`: FAILS as intended (rx 0)
- `make demo-test`: PASS, all stages
- `make lint`, `make test`: pass
- Earlier: the nightly workflow dispatched on this branch, where demo-test
  passed on ubuntu-24.04.
- PR CI (`ci.yml`) runs neither e2e-headscale nor demo-test; only nightly does.
