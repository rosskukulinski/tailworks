Last update: 2026-12-12 19:50 PT. Mixed-client gate (#912): TestMixedClient and `make e2e-mixed-client`, a nightly job that also runs on go.mod PRs, one stock-client pin, netd upstream-string pins.

# arch-mixed-client-ci (issue #912; audit 2026-12, architecture A-17)

Continues `status/headscale-stock-client.md` (#747), which put one stock
client step inside `TestTwUp/single`. This branch makes the check a gate.

## What's built

- `e2e/headscale/mixedclient_test.go`: `TestMixedClient`. A tsnet node built
  from go.mod's tailscale.com (what every tailworks node is) and the pinned
  stock Tailscale client, on the pinned Headscale, both directions:
  stock -> node (busybox wget to the node's echo; the answer must name the
  client as the verified caller) and node -> stock (a HEAD to the client's
  peerapi over WireGuard, `tailscale ping --peerapi`, so our side initiates
  that handshake). Each fails after 90 s with the peer's `tailscale status`
  line, where `rx 0` is #738's signature. Prints both versions: the
  tailscale.com module version and capability version on our side, the
  container's `tailscale version` on the other.
- `e2e/headscale/stock-client.txt`: the one place the stock client is pinned
  (`tailscale/tailscale:v1.106.4`, the minor of go.mod's tailscale.com), with
  how to bump it. `stockclient_test.go` embeds it (`StockClientImages(t)`,
  `TW_HS_CLIENT_IMAGES` still overrides) and `scripts/demo-headscale.sh`
  reads it for `CLIENT_IMAGE` (`DEMO_HS_CLIENT_IMAGE` still overrides).
  TestTwUp's step now prints both versions too.
- `make e2e-mixed-client`: the test alone, 10 s, no `deps` prerequisite (the
  package's import graph embeds nothing gitignored, so it builds without
  `make deps`). `make e2e-headscale` still runs it with everything else.
- `.github/workflows/nightly.yml`: a `mixed-client` job of its own (not a
  suite matrix entry, which is skipped on PRs). It runs every night, on
  dispatch, and on PRs matching the workflow's path filter, which now also
  has `e2e/headscale/**` and `netd/nettest/**` next to `go.mod`/`go.sum`, so
  a tailscale.com bump (Dependabot's or by hand) shows the gate's result
  before merge. `report` counts it among the nightly suites.
- `netd/upstream_pins_internal_test.go`: `TestUpstreamStringsPinned` pins
  what netd matches or sets by name and the compiler can't check: the
  login-state warnable's code (`login-state`) and error argument (`error`),
  that the warning's text carries the argument, `nodeKeyExpired` on
  control's error wording and not on a network error, `DisablePortMapping`
  setting `TS_DISABLE_PORTMAPPER`, and that the tailscale.com source go.mod
  pins (`go list -m -f {{.Dir}} tailscale.com`) still has
  `server says NodeKeyExpired` in `control/controlclient/direct.go` and
  `envknob.RegisterBool("TS_DISABLE_PORTMAPPER")` in `net/portmapper`.
- Docs: `docs/RELEASING.md` (upstream table's Tailscale row names the pin;
  "Routine updates" says a tailscale.com bump must pass the gate and move the
  pin when it crosses a minor), `docs/headscale.md`, the tailscale group's
  note in `.github/dependabot.yml`, and AGENTS.md's "You changed / Also run"
  table.

## Decisions

- Docker image, not a static binary from pkgs.tailscale.com: the Linux
  `tailscaled` needs root and `/dev/net/tun` and can't run on a macOS dev
  machine at all, while `tailscale/tailscale:<tag>` runs the same way on
  macOS (Docker Desktop, OrbStack) and on ubuntu runners, is pinned by tag,
  and the Headscale fixture is already a container. The tag is the pin; the
  log shows the exact release from inside the container.
- Reverse direction through the peerapi: every tailscaled serves it to its
  netmap peers whatever the policy says, so no grant with a user or
  `autogroup:member` destination (which `policy.Check` refuses) and no
  listener in the container.
- Versions unchanged: Headscale `v0.29.7` and `tailscale/tailscale:v1.106.4`,
  what `e2e-headscale` and `demo-headscale.sh` already used. On v0.29.7 the
  gate can test one minor at a time (#738); when a Headscale release fixes
  that, `stock-client.txt` can list two lines and `TestMixedClient` runs one
  subtest per line.
- The gate is a nightly job and a PR job, not part of `ci-ok`: whether it
  becomes required, and whether tailscale.com follows tags or main, is #917
  (needs-decision). Either policy is checkable now.

## Tests (worktree of this branch, macOS arm64, OrbStack Docker)

- `make e2e-mixed-client`: PASS, 10.4 s. Log lines:
  `tailworks side: tsnet node tw-e2e-mixed.hs.tw.test. (100.64.0.1) built from tailscale.com v1.107.0-pre, capability version 152`;
  `versions: tailworks side tailscale.com v1.107.0-pre (capability version 152); stock client tailscale/tailscale:v1.106.4 runs tailscale 1.106.4`;
  `PASS stock client -> tailworks node: HTTP answered, caller nodeId 2`;
  `PASS tailworks node -> stock client: peerapi HEAD http://100.64.0.2:46590 answered in 2 ms`.
- Deliberate break, `TW_HS_CLIENT_IMAGES=tailscale/tailscale:v1.104.7 make
  e2e-mixed-client`: FAILS as intended after 112 s (exit 2) with
  `a stock Tailscale client (tailscale/tailscale:v1.104.7) got no answer from the tailworks node tw-e2e-mixed.hs.tw.test. (100.64.0.1) in 1m30s: wget http://100.64.0.1/: exit status 1: wget: download timed out`
  and the client's line `100.64.0.1 tw-e2e-mixed tagged-devices macOS active; direct 192.168.1.236:52210, tx 3120 rx 0`.
- `make e2e-headscale` (after `make deps`): PASS, 97.7 s: TestPolicyProfile,
  TestNodeLifecycle, TestMixedClient, TestTwUp/single (with
  stock-client-v1.106.4, versions line printed), TestTwUp/separate-host,
  TestRefusesOldHeadscale.
- `go test -count=1 -run TestUpstreamStringsPinned ./netd/`: ok (0.3 s).
- `go vet -tags e2eheadscale ./e2e/headscale/...`, gofmt: clean.
- `.github/workflows/nightly.yml`: parsed with Ruby's YAML (jobs, PR paths,
  `report.needs` as intended). actionlint isn't installed here and running
  it from Docker was refused by the permission system, so it was not run.
- `sh -n scripts/demo-headscale.sh`: ok; the pin expression evaluated by
  hand yields `tailscale/tailscale:v1.106.4`; the script with no argument
  prints its usage.
- Merged `origin/master` (58 commits; one conflict, the header comment of
  nightly.yml where #1004 added its `fuzz` paragraph: both kept). On the
  merged tree: vet, the netd test, `make e2e-mixed-client` (PASS, 9.9 s) and
  the YAML parse again.
- `make lint` (once, on the merged tree): ok. `check-changes: ok (no
  upgrade-relevant paths changed)`, so no `changes/` fragment;
  `No vulnerabilities found.`; `check-secrets: ok`.
- `make demo-test` (scripts/demo-headscale.sh changed: `laptop` now comes
  from the pin file): PASS, all stages (`ok refusals`, `ok first run
  (allowed, denied, restored, killed, audit)`, `ok rerun`, `ok interrupt
  restores the grant`, `ok cleanup`, `ok run after cleanup`).
- Not run: the full `make test` (CI runs it on the PR; other branches were
  building on this machine); `make e2e-placement` and `make e2e-real` (no
  tailscale.com change here).

## Gaps and follow-ups

- The gate is a nightly job and a job on PRs that touch `go.mod`, `go.sum`,
  `e2e/headscale/**` or `netd/nettest/**`; it is not in `ci-ok`'s needs, so a
  red result is visible but does not block a merge. Making it required, and
  the tag-or-main policy, is #917.
- One path filter per workflow: `test-pg` now also runs on PRs that touch
  those two e2e paths (about 5 min of runner time, harmless).
- The deliberate break is a manual run (`TW_HS_CLIENT_IMAGES=…v1.104.7`),
  not an automated negative test: it depends on Headscale v0.29.7's
  cross-minor bug, which a Headscale release may fix.
- actionlint was not run here (not installed; a Docker-run actionlint was
  refused by the permission system). The new job runs on this PR itself,
  since the PR touches `e2e/headscale/**`.
