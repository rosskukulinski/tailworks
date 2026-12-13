Last update: 2026-12-13 PT. tailscale.com pinned to the v1.106.5 tag (was v1.107.0-pre); the dependency policy is written down (#917).

# deps-tailscale-tags-917 (issue #917, decision option a)

## What changed

- `go.mod`: `tailscale.com v1.107.0-pre` -> `v1.106.5`, via `go get
  tailscale.com@v1.106.5 && go mod tidy`. The only other change is the
  indirect `github.com/tailscale/wireguard-go` pseudo-version that v1.106.5
  requires (2026-12-04 instead of 2026-11-21). hujson, peercred and gvisor
  are already at the versions v1.106.5 requires, so nothing else moved.
  The pin comment now states the policy (tags only, how a bump is gated,
  where the stock client lives) instead of the old reason, which was stale
  anyway: it said "main commit 5030108 (2026-11-07)", but after Dependabot
  (#190651c), #737 and the #756 revert the pin was the `v1.107.0-pre` tag,
  main at 2026-11-23, 181 commits past 5030108.
- Why v1.106.5: newest stable tag (`go list -m -versions tailscale.com`
  ends `v1.106.5 v1.107.0-pre`; GitHub's latest release is v1.106.5,
  published 2026-12-11, `prerelease=false`). Relative to the old pin, the
  1.106 release branch was cut two commits before the `v1.107.0-pre` tag
  (`3ec7c0c feature/conn25: enforce token verification` and the
  `VERSION.txt: this is v1.107.0` bump) and carries 22 release-branch
  commits (taildrop symlink fixes, k8s-operator hardening, post-quantum
  session reporting, controlhttp preferring HTTPS, Alpine 3.24, service VIP
  sweep fix, VERSION.txt bumps). Nothing in netd needs the two dropped main
  commits: the tree builds and vets, and `netd.TestUpstreamStringsPinned`
  still finds the strings netd matches by name.
- `docs/RELEASING.md`: new section "The tailscale.com dependency" (tags
  only; bumps are deliberate PRs gated by `make e2e-mixed-client`,
  `e2e-headscale`, `e2e-placement`, `e2e-real`, `demo-test` on a minor
  crossing; test clients stay on the pin's minor; and the 2026-12-10
  misdiagnosis: test two stock clients against each other before blaming a
  tailscale.com version for a Headscale connectivity failure). The
  upstream table's Tailscale row points at it.
- `docs/headscale.md`: no longer names `v1.107.0-pre`; points at `go.mod`
  and the policy.
- `.github/dependabot.yml`: the tailscale group's note names the policy and
  why no `ignore` rule is needed. Checked against dependabot-core's
  `go_modules` `LatestVersionFinder`: `filter_prerelease_versions` keeps
  pre-releases only when `wants_prerelease?`, which is
  `dependency.numeric_version.prerelease?`, so from a tag Dependabot offers
  tags only. (The security-fix path adds advisory-boundary pseudo-versions
  on purpose; that is a security PR, reviewed like any other.) No ignore
  rule added, no other dependency touched.
- `e2e/headscale/stock-client.txt` unchanged (`tailscale/tailscale:v1.106.4`):
  same minor as the new pin, which is what the policy requires. The
  observability sidecar default (`deploy/observability/compose.yaml`,
  1.106.4) is on that minor too. Headscale stays v0.29.7 everywhere.
- `changes/deps-tailscale-tags-917.md`: `kind: fix`, `upgrade: []`
  (`make changes-check` asks for nothing: go.mod is not an upgrade path).
- `security/LEDGER.md`: no hypothesis row covers this (grep 917,
  tailscale.com, pin, tag); not edited.

## Tests (worktree of this branch on origin/master 7069d53e, macOS arm64, Go 1.27.5, OrbStack Docker)

- `go build ./...`: ok. `GOOS=linux GOARCH=amd64 go build ./...`: ok.
  `GOOS=linux GOARCH=arm64 go build ./...`: ok.
- `go test -count=1 -run TestUpstreamStringsPinned ./netd/`:
  `ok  	github.com/rosskukulinski/tailworks/netd	0.324s`.
- `make e2e-mixed-client`: PASS, 10.52 s. Log:
  `tailworks side: tsnet node tw-e2e-mixed.hs.tw.test. (100.64.0.1) built from tailscale.com v1.106.5, capability version 152`;
  `versions: tailworks side tailscale.com v1.106.5 (capability version 152); stock client tailscale/tailscale:v1.106.4 runs tailscale 1.106.4`;
  `PASS stock client -> tailworks node: HTTP answered, caller nodeId 2`;
  `PASS tailworks node -> stock client: peerapi HEAD http://100.64.0.2:46590 answered in 2 ms`;
  `ok  	github.com/rosskukulinski/tailworks/e2e/headscale	10.759s`.
- `ruby -ryaml` parse of `.github/dependabot.yml`: valid, gomod groups
  `tailscale,go-minor-patch`. `go run ./internal/catalog/changes validate
  changes/deps-tailscale-tags-917.md`: valid.
- `make e2e-headscale` (after `npm ci && make deps`): PASS, 109.9 s, all
  tests: `--- PASS: TestPolicyProfile (2.55s)`, `--- PASS: TestNodeLifecycle
  (7.08s)`, `--- PASS: TestMixedClient (11.09s)` (`stock-client-v1.106.4`),
  `--- PASS: TestTwUp (78.15s)` (`single` 44.79 s with its
  `stock-client-v1.106.4` step, `separate-host` 33.36 s),
  `--- PASS: TestRefusesOldHeadscale (10.88s)`;
  `ok  	github.com/rosskukulinski/tailworks/e2e/headscale	109.909s`.
  Versions printed: `tailworks side tailscale.com v1.106.5; stock client
  tailscale/tailscale:v1.106.4 runs tailscale 1.106.4`.
- `make lint`: ok. `check-changes: ok (no upgrade-relevant paths changed)`,
  `No vulnerabilities found.`, `check-secrets-test: ok (11 fixtures)`,
  `check-secrets: ok`; gofmt, vet (all tag sets), staticcheck, api-check,
  compat-check clean.
- `make e2e-placement` (named as a bump gate by the policy): PASS, 61.1 s:
  `--- PASS: TestD1SurvivesRestartAndMove (21.23s)`, `--- PASS:
  TestUpJoinHermetic (13.89s)`, `--- PASS: TestSmartPlacementHermetic
  (17.04s)`, `--- PASS: TestR2MoveBetweenHosts (8.64s)`;
  `ok  	github.com/rosskukulinski/tailworks/e2e/placement	61.108s`.
- `make test`: `test-go` ran with `make lint`, `make e2e-headscale` and
  `make e2e-placement` in parallel on a machine other agents were using;
  74 packages ok, one failure: `--- FAIL: TestCLIEndToEnd (31.14s)`,
  `cliflow.go:798: (e) new request to killed sub-agent: 410
  {"code":"object_killed",...} after 7.004062458s`. The response was the
  right one (the tombstone's 410 object_killed); only the step's 1 s
  latency bound tripped (`r.Dur > e.tmo(time.Second)`), which AGENTS.md
  names as the usual flake on a loaded runner. Alone afterwards,
  `go test -race -count=1 -v -run 'TestCLIEndToEnd$' ./cmd/tw/`:
  `--- PASS: TestCLIEndToEnd (30.36s)`, with `e_kill_cascade: PASS cli
  300ms, push 219.2 ms, new requests → 410 object_killed in ≤5ms, via
  workload 410 killed` (`killed_new_request_ms: 5.382`), so the killed-node
  path on v1.106.5 answers in milliseconds as before. `make` stopped at
  `test-go`, so `test-js` and the whole `cmd/tw` package were run again
  separately (below).
- `make test-js` (separately): ok, exit 0; node test runs `tests 7 / pass
  7`, `tests 11 / pass 11`, `tests 76 / pass 76`, `tests 16 / pass 16`,
  `tests 3 / pass 3`, `fail 0` in each.
- `go test -race -count=1 -timeout 20m ./cmd/tw/` (the whole package again,
  alone): `ok  	github.com/rosskukulinski/tailworks/cmd/tw	145.314s`.
- `make test-docs` on the final tree (after the last wording edits to
  docs/RELEASING.md): ok (`docs`, `agent`, `internal/catalog`,
  `internal/compatdoc`, and cmd/tw's CLIReference/DesignDocs/DocRefCheck/
  DocPolicySnippets/Skill tests).

## Not run

- `make e2e-real`: needs a real tailnet and its credentials. The policy
  lists it for a bump, so the maintainer may want to run it before merging.
- `make demo-test`: the policy asks for it when the minor moves; it does not
  here, and `scripts/demo*.sh` are unchanged.
