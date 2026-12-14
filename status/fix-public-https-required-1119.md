Last update: 2026-12-13 PT. #1119: a deploy with tailworks.jsonc "public" routes on a tailnet without HTTPS certificates fails with https_required (412) before it replaces the active deployment.

# fix-public-https-required-1119

Issue #1119: ADR-029 D6 step 3, the HTTPS half. #1109 documented the gap
in ADR-029's implementation notes. Before this branch, an app with
`"public"` routes deployed on a tailnet without HTTPS certificates. hostd's
Funnel listener then failed to open and was retried on every sync,
`tw doctor` failed its `https_certs` row, and `tw deploy --wait-public`
timed out.

## Change

- **netd** (`netd/tailnethttps.go`): `Registry.CheckHTTPSCerts(ctx, id)`
  runs the registry's certificate source for a ready node and returns its
  refusal. The source is `Config.HTTPSCert`, by default `tailnetCerts`,
  which is `checkTailnetCerts` on the node's `StatusWithoutPeers`. It
  opens no listener and fetches no certificate. A pending node gets
  `identity_pending`, a killed or closed one `killed`, an unknown one
  `ErrNotFound`.
- **hostd** (`hostd/publichttps.go`, new): `checkPublicHTTPS`. When the
  assignment carries `Public` (exposed or not), it waits for the workload
  node (`tailnetHTTPSReadyWait`, 90 s), then calls `CheckHTTPSCerts` on
  it. HTTPS certificates are tailnet-wide, and the public node only
  starts after activation (`applyPublic`), so the workload node answers
  for it. A `tailnet_https_unavailable` answer becomes
  `&apiError{Code: "https_required"}`, whose detail names the fix:
  enable HTTPS Certificates in the admin console (DNS page; MagicDNS must
  be on too) and deploy again, or remove `"public"` from tailworks.jsonc.
  `errStatus` maps the code to 412. Any other error also fails the
  deploy, wrapped ("public routes: …"), as `applyTailnetHTTPS` does.
- **hostd/workload.go**: one call in `deploy`, right before
  `applyTailnetHTTPS`, so a refusal comes before the deploy touches the
  node's :443 listener.
- **Docs**: `docs/errors.md` `### https_required` (412 · hostd, When and
  Fix, in sorted position); the **HTTPS** bullet of
  `docs/public-ingress.md`; ADR-029's implementation note "Deploy
  preflight (D6), step 3": the HTTPS half is built (hostd, at deploy); the
  Funnel half is not, and step 2's policy check and `tw doctor`'s
  `funnel_attr` row cover it.
- No `changes/` fragment: `make changes-check` didn't ask for one (no
  upgrade-relevant paths).

Out of scope, as the issue says: the Funnel-flag half of step 3, and a
dry-run answer (`mgmt.PreflightBundle`; mgmt has no node on the tenant's
tailnet to ask).

## Findings

- **testcontrol reports certificates.** testcontrol puts
  `<hostname>.ttest.ts.net` in every node's `CertDomains` and sets
  MagicDNS on (nettest's DNS config is `Proxied`), so netd's own check
  passes under it, although testcontrol can't actually issue a
  certificate. The existing public tests (`hostd/public_test.go`,
  `hostd/public_race_test.go`) therefore pass unchanged with no
  certificate source, so hostdtest needed no change. The same goes for
  `tw dev` (its local control is testcontrol) and the hermetic process
  tests (`e2e/dataplane` routing, `tw-hostd -test-public-listen-dir`).
  `TestCheckHTTPSCerts` pins that behaviour: if a tailscale bump changes
  it, that test fails first and names the cause.
- **Headscale.** mgmt refuses public routes on a Headscale-profile tenant
  first (`profile_unsupported`), so on that profile a deploy never gets as
  far as `https_required`. The errors.md entry says so.
- **Pre-existing, unchanged: the entry node's name.** Say the refused
  deployment is the workload's first with public routes. mgmt renamed the
  entry node to its ID-derived name when it accepted the deploy
  (`syncEntryNodeName`, #714), and the host's deploy applies that rename
  before this check. So the active deployment keeps serving, but under
  the new name. Any host-side failure of such a deploy does the same.
- **Known cost** (accepted in the issue): a public deploy now waits for
  its workload node to join before it starts workerd, as a
  `tailnet.https` deploy does.

## Tests

New:

- `hostd/publichttps_test.go` `TestPublicHTTPSRequired`: one workload,
  with the tailnet's certificates switched through the seam
  (`hostdtest.Options.TailnetHTTPSCert`).
  - v1 without public routes deploys, and nothing asks about
    certificates.
  - v2 with public routes, no certificates: mgmt's view of the deployment
    (what `tw deploy` reads) is `failed` with
    `https_required: … enable HTTPS Certificates in the admin console (DNS page; MagicDNS must be on too) … remove "public" …`.
    v1 keeps serving, the host still reports v1 as the active
    deployment, and no `_public` node exists.
  - Certificates on, v3 deployed again: it goes active, its public node
    comes up, and a public request through the fake Funnel listener
    reaches v3.
  - With the call in `deploy` disabled, the test fails ("active, want
    failed with https_required").
- `netd/tailnethttps_test.go` `TestCheckHTTPSCerts`: the source's refusal
  comes back as `tailnet_https_unavailable` (412). The source is asked for
  the node's MagicDNS name without the trailing dot, once per check. No
  :443 listener opens, and an unknown ID gets `ErrNotFound`. Without an
  injected source, the default check passes on testcontrol's netmap.

Commands, on macOS arm64 (Go 1.27.5), at the load shown:

- `go test -race -count=1 -run 'TestPublic|TestTailnetHTTPS|TestServiceHTTPS' ./hostd/`:
  ok (TestPublicHTTPSRequired 2.3 s, TestTailnetHTTPS, TestPublicIngress,
  TestPublicIngressConcurrentApply). The existing public tests are
  unchanged.
- `go test -race -count=1 -run 'TestCheckHTTPSCerts|TestCheckTailnetCerts|TestTailnetHTTPS' ./netd/`:
  ok.
- `make lint`: ok (api-check, compat-check, changes-check "no
  upgrade-relevant paths changed", gofmt, vet, staticcheck, govulncheck
  "No vulnerabilities found", check-secrets).
- `make test-docs`: ok. `TestErrorCodesHaveCatalogEntries` fails when
  the `### https_required` heading is renamed, so the entry is enforced.
- `make test`, first run at load 13 rising to 34: 74 packages ok, and
  `hostd` failed in `TestR2Binding/fs/worker/Multipart`. A 5 MiB ranged
  get came back cut off after 36 s, past the suite's 30 s HTTP client
  timeout. That test has no public routes, and it passes alone
  (`go test -race -count=1 -run TestR2Binding ./hostd/`, ok, 8.4 s).
  A load flake, not filed.
- `make test`, rerun at load 10.6: ok (78 Go packages, including
  `TestPanicIsolation` and `./e2e/...`, plus the JS suites).
- `TW_DP_SCENARIO=public TW_DP_DURATION=2m make e2e-dataplane-routing`
  (not required for this change, but it deploys a public app through real
  `tw-mgmt` and `tw-hostd` processes on testcontrol, and the nightly runs
  it): ok, seed 20261214, 164 s. The faults were cut-short, cut-takeover
  (h1 → h2 after 45.4 s), move, and four route changes. N0–N6 all held,
  including N4: 273 gate requests, 0 route changes not applied within
  10 s. So the check passes there, and the new wait for the workload node
  before activation stays within the loop's bounds.

Skipped:

- `make e2e-compat`: the deploy path changed only by the new check, with
  no change to bundling, bindings or the runtime wrapper.
- `make e2e-public`: it needs a real tailnet with Funnel and credentials.
  No other suite in AGENTS.md's table applies: no mgmt, placement,
  locks, workerd pin or upgrade-relevant change.
