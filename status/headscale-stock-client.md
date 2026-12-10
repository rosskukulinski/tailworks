Last update: 2026-12-10 08:30 PT. Stock-client check in e2e-headscale, demo-test nightly, bounded demo waits (#738); found #746.

# headscale-stock-client (#738 prevention)

## What's built
- `e2e/headscale/stockclient_test.go`: in `TestTwUp/single`, after the tsnet
  client's call, each of `StockClientImages` (stock `tailscale/tailscale`
  containers, currently v1.104.7 and v1.106.4; `TW_HS_CLIENT_IMAGES`
  overrides) joins the test's Headscale as an untagged user and GETs the
  workload with busybox wget. The workload must answer with that client's node
  ID and user as the verified caller. On timeout (90 s) the failure gives the
  client's `tailscale status` line for the node (`tx N rx 0`). Each client is
  a subtest. The client reaches Headscale over a per-client Docker network, by
  container name. Skipped for an external `TW_HEADSCALE_URL`.
- `scripts/demo-headscale.sh`: Headscale and `laptop` share a Docker network
  (`tw-demo-hs-net`). The login server is `http://tw-demo-hs:8080` instead of
  `host.docker.internal`, which Linux runners don't have.
- `scripts/demo.sh`: no change here. Bounding `wait_for` landed separately in
  #745 (180 s in all), and this branch takes that version.
- `.github/workflows/nightly.yml`: `demo-test` matrix entry (30 min).
- `.github/dependabot.yml`: the tailscale group's note lists
  `make e2e-headscale` (stock-client check) and `make demo-test`.

## Findings
- The check catches #738: with `tailscale.com@v1.107.0-pre`, client 1.104.7
  fails with `tx 3120 rx 0`.
- **Master fails with the current stable client 1.106.4** (`tx 27120 rx 0`).
  It's version skew in both directions (5030108: 1.104 ok, 1.106 fails;
  v1.106.4 and v1.107.0-pre: 1.104 fails, 1.106 ok). Filed #746
  (needs-decision). Until that's settled, nightly e2e-headscale fails on
  `TestTwUp/single/stock-client-v1.106.4`.
- Docker Hub's `tailscale/tailscale:stable` is still 1.104.7, so demo-test
  passes on master for now.
- PR CI (`ci.yml`) runs neither e2e-headscale nor demo-test.

## Tests
- `make lint`: pass (after merging origin/master)
- `make test`: pass (local; mbp unreachable)
- `make demo-test`: PASS, all stages (client `:stable` = 1.104.7), both
  before and after merging #745's `wait_for`
- `DEMO_HS_CLIENT_IMAGE=tailscale/tailscale:v1.106.4 sh scripts/demo_test.sh`
  (before #745, with this branch's own 60 s bounded wait_for): fails as
  expected at step 5 in 1 min 39 s in all. That confirms #746 through the
  demo as well.
- `make e2e-headscale`: TestPolicyProfile, TestNodeLifecycle,
  TestTwUp/separate-host, TestRefusesOldHeadscale and
  TestTwUp/single/stock-client-v1.104.7 pass.
  TestTwUp/single/stock-client-v1.106.4 FAILS (#746, a real bug on master).
- With `tailscale.com@v1.107.0-pre` (temporary, reverted): stock-client
  1.104.7 FAILS (rx 0), 1.106.4 passes.
- With `tailscale.com@v1.106.4` (temporary, reverted): 1.104.7 FAILS,
  1.106.4 passes.
