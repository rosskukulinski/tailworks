# Fuzzing workstream (ws-fuzzing), audit 2026-12

Status: first wave landed 2026-12-12. 27 new fuzz targets in 13 new test
files, every seed-only run green, every target fuzzed for its budget;
12 findings (1 Medium, 7 Low, 4 Info), none withheld, plus FZ-13 and
FZ-14 (both Low, fixed in #1047) from the #951 property test on the public ingress,
and FZ-15 (Info, fixed for #1182) from the nightly run.
Nothing in production code was changed: each finding is written up here
with its fix.

This report is the fuzzing programme for tailworks: what parses untrusted
bytes (§1), how fuzzing should run here for good (§2), what the first wave
did and found (§3, §4), and the issues to file (§5). It covers tailworks'
own Go code in every process (`tw`, `tw-mgmt`, `tw-hostd` with its embedded
netd, `tw-vmhelper`, `tw-guestd`). workerd itself is out of scope.

How to reproduce:

- Seed-only runs (what `make test` runs; must stay green):

  ```sh
  go test -run '^Fuzz' ./netd/sbxnet/ ./internal/publicspec/ ./netd/publicip/ \
    ./internal/releasesig/ ./hostd/bundle/ ./hostd/gen/ ./internal/termsafe/ \
    ./internal/caps/ ./internal/srcmap/ ./internal/pages/
  go test -run '^Fuzz(ChainHashAgreement|CanonicalizeRaw)$' ./mgmt/
  go test -run '^(FuzzStripIdentityHeaders|TestIdentityHeadersSetByTailworksAreStripped)$' ./netd/
  ```

- Strict mode. Every finding in §4 has an assertion in its harness that
  fails today. By default the harness logs the gap, so `make test` stays
  green; `TW_FUZZ_STRICT=1` makes it fail. Each fix drops its gate, and once
  all are fixed the variable goes away. A nightly fuzz run should set it
  (§2.4).
- A campaign (one target):

  ```sh
  go test -run '^$' -fuzz '^FuzzDNS$' -fuzztime=180s -fuzzminimizetime=10s -parallel 4 ./netd/sbxnet/
  ```

- Crash inputs are not in the tree (nothing under `testdata/fuzz/`). They
  are reproduced inline in §4; the raw files are under
  `/tmp/tw-audit-2026-12/crashes/<pkg>/<Fuzz>/` on the audit machine.

## 1. Untrusted-input inventory

Score = T × B × C ÷ (1 + K), where

- T, trust distance of the input: 3 internet, tenant code or tenant config
  read at runtime; 2 host ↔ mgmt, release artefacts, guest ↔ host;
  1 operator, admin or the CLI's own machine.
- B, blast radius of a bug: 3 a crash or forgery in mgmt, hostd or a root
  helper; 2 one object's netd or worker path, or a cross-tenant logic error;
  1 the tenant's own deploy or the operator's terminal.
- C, parser complexity: 3 hand-rolled binary, text, regex or state machine;
  2 structured decode plus semantic rules; 1 a typed JSON decode.
- K, coverage before this audit: 0 none, 1 unit tests, 2 unit tests and a
  fuzz target.

Boundaries are THREAT-MODEL.md §2 (B1 tenant ↔ platform, B3 object ↔
object, B4 host ↔ mgmt, B6/B7 admin and agents ↔ mgmt, B8 internet ↔
workload, B9 release ↔ host, B10 mgmt → host, B11 workload → internet).
"Wave" says where the target sits in the plan: 1 = fuzzed in this report,
2 = next harness batch (§5), 3 = needs more than `testing.F` (sockets,
differential against another implementation), – = not worth a harness.

| # | Parser (file:line) | Input, boundary | Format | Process; consequence of a bug | Tests | Fuzz | Score | Wave |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | `sbxnet.(*Proxy).DNS` (netd/sbxnet/dns.go:14) | container's DNS queries, B1 | DNS wire | hostd (netd embedded); a panic takes the host down | 3 files | FuzzDNS (new) | 13.5 | 1 |
| 2 | `sbxnet.(*Proxy).Intercept`, `parseAddr`, `sniff` (sbxnet.go:172, 212, 762) | tenant container config; TLS ClientHello bytes, B1 | host:port text; TLS | hostd; misrouted or refused flows, panic | 3 | FuzzIntercept (new); sniff not yet | 13.5 | 1, 2 |
| 3 | `kvwire.Decode`, `Fold`, `Page`, `CheckKey`, `CheckMetadata` (internal/kvwire/kvwire.go:73, 129, 154, 93, 108) | KV entries tenant code wrote to the bucket, B1/B2 | binary header + JSON | hostd store path; panic or a key that reads another tenant's entry | 2 | none | 13.5 | 2 |
| 4 | `proto.ReadFrame`, `Msg` lines; `agent.route`, `fcExec.demux` (guest/proto/proto.go:366; hostd/vm/agent.go:141; container.go:253) | guest (tenant container) → host agent, B1 | 5-byte framed; JSON lines (4 MiB scanner) | hostd; panic or exec stream confusion | 1; 19 | none | 13.5 | 2 |
| 5 | `oci.ParseManifest`, `ParseRef`, `NewVerifier` (internal/oci/oci.go:88, 161, 187) | registry responses for tenant-chosen images | JSON, digests | hostd/imagebuild; wrong layer accepted, panic | **none** | none | 12 | 2 |
| 6 | `gen.ReadConnectLine`, `VerifyConnectOnce` (hostd/gen/connect.go:53, 92) | tenant workerd bytes on the egress socket, B1 | line + JSON | hostd; tunnel to an unintended destination | 38 | FuzzReadConnectLine (new) | 9 | 1 |
| 7 | `gen.VerifyEgress`, `VerifyTicket` (hostd/gen/mac.go:56, 164) | tenant request headers, B1/B3 | MAC strings | hostd; cross-object impersonation (RT-04) | 38 | FuzzVerifyEgress, FuzzVerifyTicket (new) | 9 | 1 |
| 8 | `publicspec.CanonicalPath`, `MatchAny` (internal/publicspec/publicspec.go:316, 288) | internet request path (Funnel), B8 | URL path | netd in hostd; route confusion, `/_tw` reach | 3 | FuzzCanonicalPath (new) | 9 | 1 |
| 9 | `caps.Intersect` (internal/caps/caps.go:32) | tenant `lim`, WhoIs CapMap, B3 | JSON | netd in hostd; a child wider than its spawner | 2 | FuzzIntersect (new) | 9 | 1 |
| 10 | `srcmap.Parse`, `Lookup`, `MapStack` (internal/srcmap/srcmap.go:50, 118, 228) | tenant bundle's source map, B1/B4 | JSON + VLQ | hostd; panic on a stack trace | 2 | FuzzParseLookup (new) | 9 | 1 |
| 11 | `bundle.Parse`, `Unpack`, `StripJSONC` (hostd/bundle/bundle.go:235, 546, 635); mgmt wrappers `ParseTwConfig`, `BundleStateful`, `BundleCrons`, `bundleFiles`, `BundleContainers` (mgmt/bundle.go:136, 158, 227, 259, 304) | tenant deploy bundle, B4 (tenant-authored) | tar + JSONC | hostd and mgmt; path escape, config read two ways | 19; 126 | FuzzUnpack, FuzzParse, FuzzStripJSONC (new) | 9 | 1, 2 |
| 12 | `releasesig.Verify`, `ParseAllowedSigners`, `ExtractTarGz`, `VerifyTree` (internal/releasesig/releasesig.go:153, 58, 219; extract.go:24) | release tarball from GitHub, B9 | SSHSIG binary; tar.gz | hostd (`tw-hostd upgrade`) and `tw upgrade`; code as the host user | 2 | 4 targets (new) | 9 | 1 |
| 13 | `r2wire` object refs, order and window (internal/r2wire) | tenant-written bucket objects, B1 | JSON | hostd store path | 2 | none | 9 | 2 |
| 14 | workerd config generation (hostd/gen, pinned by hostd/gen/capnp_quote_test.go:17) | tenant class and binding names, B1 | capnp text, built by quoting (no text/template) | hostd; config injection into the tenant's own workerd | 38 | none | 9 | 2 |
| 15 | `helperapi.ReadRequest`, `ParseRights`; the helper's `StartRequest` checks (hostd/vm/helperapi/api.go:402, 362; hostd/vm/helper) | hostd → tw-vmhelper (root), B1-adjacent | JSON + SCM_RIGHTS | tw-vmhelper as root; I8 | 1; 5 | FuzzRegionTable (existing) | 6 | 2 |
| 16 | `nodecert.Verify`, `Decode` (internal/nodecert/nodecert.go:63, 93) | certificates presented across tenants, B3/B4 | b64url.JSON.sig | netd; accepting a forged lim | 1 | none | 6 | 2 |
| 17 | `Mgmt.IngestAudit`, `Canonicalize`, `HashRecord`, `VerifyChain` (mgmt/service.go:3106; mgmt/audit.go:27, 51, 103); `mgmtapi.ChainHash` (hostd/mgmtapi/client.go:595) | host audit records, B4 | JSON | mgmt; chain divergence = silent audit loss (I4) | 126 | FuzzChainHashAgreement, FuzzCanonicalizeRaw (new) | 6 | 1 |
| 18 | `bundle.ParseRedirects`, `ParseHeaders`, `compilePattern` (hostd/bundle/assetrules.go:108, 166, 52) | tenant `_redirects`, `_headers`, B4 | text → regex | hostd → router worker; rule compiled to a regex that behaves differently in JS | 19 | FuzzParseRedirects, FuzzParseHeaders (new) | 6 | 1 |
| 19 | `publicip.Blocked`, `SpecialName`, `ParseAllowlist` (netd/publicip/publicip.go:38, 72, 114; ports.go:36, 72); `internetRoute`, `internetBlocked` (netd/internet.go:79, 115) | resolver answers steered by the tenant; its allowlist, B11 | IPs, names | hostd; SSRF to metadata or the tailnet | 3; 33 | FuzzBlocked, FuzzAllowlistEntry, FuzzSpecialName (new) | 6 | 1 |
| 20 | `obs.ParseTraceparent`, `ParseFilter`; `/v1/tail` decode (internal/obs/trace.go:46; record.go:205; hostd/telemetry.go:505, 4 MiB) | tenant events and headers, B1 | text; JSON | hostd; panic, log forgery | 3; 138 | none | 6 | 2 |
| 21 | `isUpgrade`, hop-by-hop and WebSocket paths (netd/public_serve.go:560, 654; public_conns.go; upstream_early.go) | internet requests, B8 | HTTP | netd; request smuggling class | 33 | TestPublicIngressProps (new, #951: a property test through the real listener and proxy, not testing.F) | 6 | 3 |
| 22 | hostd host API decoders `apiReq`, `storeReq`, `queueAPIReq` (hostd/http.go, stores.go, queues.go; 1 MiB) | tenant workerd → hostd, B1 | typed JSON | hostd; the semantic checks (row 3) are the real target | 138 | none | 4.5 | – |
| 23 | mgmt `/v1` decoding `readJSON` (mgmt/server.go:189, 64 MiB; 14 uses in mgmt/v1.go); kin-openapi validation is **test-only** (mgmt/api/v1/validate.go) | tenants, admins, agents, B6/B7 | typed JSON | mgmt; handlers are the only validator in production | 126 | none | 4.5 | 3 |
| 24 | `/mcp` `rpcRequest` (mgmt/mcp.go:229, 256) | agents, B7 | JSON-RPC | mgmt | 126 | none | 4.5 | 3 |
| 25 | `isIdentityHeader`, `stripIdentityHeaders`, `CallerFromWhoIs` (netd/ingress.go:126, 144, 95) | client headers; WhoIs CapMap, B8/B1 | HTTP headers; JSON | netd; identity spoofing (I9) | 33 | FuzzStripIdentityHeaders (new) | 4.5 | 1 |
| 26 | `auditfmt.Describe` (internal/auditfmt/auditfmt.go:14) | host and tenant detail maps shown to admins, B4 → B6 | map[string]any | mgmt UI, `tw audit`; panic on a type assertion, unsafe text | 2 | none | 4 | 2 |
| 27 | `pages.ParseRoutesJSON`, `Patterns` (internal/pages/pages.go:210, 167) | tenant project, B4 | JSON | mgmt, hostd | 2 | FuzzParseRoutesJSON, FuzzPatterns (new) | 4 | 1 |
| 28 | `queuecfg.Parse`, `FromWrangler`; `svcbind.FromWrangler`; `compatflags.InBundle` (internal/queuecfg/queuecfg.go:176, 195; internal/svcbind/svcbind.go:42; internal/compatflags/compatflags.go:119) | tenant wrangler config, B4 | JSONC | mgmt, hostd | 1; 1; 1 | none | 4 | 2 |
| 29 | `termsafe.String`, `Line`, `Text`, `JSON`, `CheckName` (internal/termsafe/termsafe.go:29, 33, 38, 138; input.go:14) | tenant and internet strings on the operator's terminal, B1 → operator | UTF-8 | `tw`; terminal injection (I5) | 3 | FuzzString, FuzzJSON (new) | 3 | 1 |
| 30 | `arch.KernelArch` (hostd/vm/arch.go:34) | operator-supplied kernel | ELF header | hostd | 19 | none | 3 | 3 |
| 31 | `policy.parseStd`, `MergeWith`, `AllowsAll` (internal/policy/policy.go:405, 278; allowall.go:16) | tailnet policy (admin), B5 | HuJSON | `tw`, mgmt | 7 | FuzzMergeAdditive (existing) | 3 | – |
| 32 | mgmt queues `readJSON` (mgmt/queues.go:923, 938, 952) | hosts and tenants, B4/B7 | typed JSON | mgmt | 126 | none | 3 | – |
| 33 | `headscale.(*Client).do`, `tsapi.(*Client).do` (internal/headscale/headscale.go:272; internal/tsapi/tsapi.go:130; 1 MiB caps) | control plane responses, B5 | typed JSON | mgmt | 1; 3 | none | 3 | – |
| 34 | version and protocol strings (internal/version) | mgmt ↔ host, B4 | text | both; refused upgrade | 1 | none | 2 | – |
| 35 | `d1mig.Split` (internal/d1mig/d1mig.go:214) | tenant SQL migrations | SQL text | `tw`; a statement split wrong | 1 | none | 1.5 | 3 |
| 36 | webhook delivery `urlOrigin`, `notifyClient` (mgmt/notify.go:151, 493) | admin-set webhook URLs, B6 | URL | mgmt; dials over the tailnet only, so no public SSRF surface | 126 | none | 1.5 | – |
| 37 | WhoIs CapMap values (netd/ingress.go:95) | admin policy, B5 | JSON passthrough | netd | 33 | none | 1.5 | – |
| 38 | mgmt UI forms `ParseForm` (mgmt/ui/ui.go:602…; approvals.go:220; cordon.go:18) | admin browser, B6 | form fields | mgmt; the review topic is CSRF and authorization, not parsing | 13 | none | 1.5 | – |
| 39 | `schema.CheckTw` (schema/schema.go:71) | tenant config at `tw deploy` | HuJSON | `tw` | 1 | none | 1 | – |
| 40 | `imagebuild.Plan` (internal/imagebuild/imagebuild.go:74); `acmecache.LinkFrom` (internal/acmecache/acmecache.go:102) | tenant Dockerfiles; operator paths | text | `tw`, hostd | 3; 1 | none | 1 | – |
| 41 | `esbundle.Build`, `BuildApp` (internal/esbundle/esbundle.go:89, 99) | tenant source | esbuild is the parser | `tw` | 4 | none | 0.5 | – |
| 42 | `pushAuth.check`, `lookup` (hostd/pushauth.go:144, 82) | mgmt → host push API, B10 | no parser (WhoIs peer check) | hostd | in hostd's 138 | n/a | – | – |
| 43 | `agent.Skills` (agent/agent.go:49); internal/release notices and roots | embedded in the binary | Markdown | repo-controlled, not untrusted | 3 | n/a | – | – |

Answers to the specific questions in the brief:

- **Does kin-openapi validate at runtime?** No. `mgmt/api/v1/validate.go` is a
  test-only middleware ("production handlers do not pay for it"). In
  production each handler's typed decode and its own checks are the
  validation. That makes the OpenAPI document a free oracle: §5 proposes a
  differential harness (a body the handler accepts but the spec refuses is
  a validation gap).
- **capnp generation: text templating or typed builder?** Neither
  `text/template` nor a typed builder: the workerd config is built as text
  with a quoting function, and `TestCapnpConfigNotInjectable`
  (hostd/gen/capnp_quote_test.go:17) pins the quoting. A differential
  fuzz against a small capnp text tokenizer is wave 2 (§5).
- **Webhook URL validation (mgmt/notify.go):** webhooks are delivered over
  the tailnet dialer only (notify.go:493), so an admin cannot point mgmt at
  the internet or at the host's own metadata service through it.
- **`Tailworks-Binding`** is set by a calling node and honoured by the callee,
  so netd keeps it on ingress by design (ADR-053, ledger H-binding-wire);
  the identity-header harness lists it as the one deliberate exception.

## 2. Program design

### 2.1 Baseline: Go native fuzzing

`testing.F` (Go 1.18+) with no new dependencies. Conventions, all followed
by the first wave:

- One file per topic, `<pkg>/fuzz_<topic>_test.go`, external test package
  (`<pkg>_test`) unless the oracle needs an unexported symbol (netd's
  `isIdentityHeader`, sbxnet's `parseAddr`), then package-internal.
- One `Fuzz*` per parser entry point, with a doc comment naming the input
  source, the boundary and the oracle. A harness is a specification the
  reader can check against the design docs, not a smoke test.
- Seeds inline with `f.Add`, taken from the existing unit tests, the design
  docs' examples and the ledger's past attacks. `testdata/fuzz/<FuzzName>/`
  is reserved for minimized reproducers of **fixed** crashes (Go runs them
  as seeds, so they are the regression corpus); nothing lands there before
  its fix.
- Seeds run under `go test` with no flags, so `make test` and CI already
  run every harness in seed mode at no extra cost. A harness must pass its
  seeds; a gap it knows about is gated by `TW_FUZZ_STRICT` and listed in §4
  until fixed.
- Harnesses bound their own inputs where the code under test does not (the
  fuzz engine has no per-input memory limit): a 1 TiB `tar.Header.Size`
  seed OOM-killed the first releasesig seed run; `srcmap` returns early
  over 64 KiB.

### 2.2 Oracles

What each harness asserts, by kind. The valuable ones are independent of
the implementation: a second implementation, a reference table or an
invariant from the design docs.

| Kind | Where used | Reference |
| --- | --- | --- |
| Differential against a second implementation | `CanonicalPath` vs `net/url` and `path.Clean`; `StripJSONC` vs `hujson.Standardize` + `encoding/json`; `isIdentityHeader` vs the list of headers tailworks itself sets (grep of `Header.Set` and the `Header*` constants); `publicip.Blocked` vs a `netip.Prefix` table from docs/security-model.md plus cloud metadata addresses; hostd `ChainHash` vs mgmt `HashRecord`/`Canonicalize` | the two must agree on every input |
| Negative security | `releasesig.Verify`, `VerifyTicket`, `VerifyEgress`, `VerifyChain` | no byte change to a signature, MAC, ticket or record is ever accepted; a sibling object, another key or an expired clock is refused; a nonce replays once |
| Containment | `caps.Intersect`; `ExtractTarGz`; `bundle.Unpack`; `publicspec.MatchAny` | the result only narrows the grant; nothing is created or resolved outside the target directory; every path is relative and clean; a matched path stays under its route |
| Round trip | `Pack`∘`Unpack`; `url.ParseRequestURI(u.EscapedPath())` | identity |
| Idempotence | `Canonicalize`, `CanonicalPath`, `termsafe`, `Intersect`, `Patterns` | f(f(x)) = f(x) (Intersect fails this: FZ-05) |
| Structural | `termsafe` output | no C0 (but TAB/LF where allowed), DEL, C1, bidi controls, U+2028/9, invalid UTF-8; JSON stays valid with the same decoded value |
| Well-formedness | `sbxnet.DNS` answers | same ID, QR set, question echoed, A records only inside the 198.18.0.0/15 pool and bound to a name, nothing for non-A/non-INET/opcode ≠ 0 |
| Never panics, bounded | every target | `ReadConnectLine` never over-reads or accepts a line over `MaxConnectLine`; `ParseHeaders` ≤ `MaxHeaderRules`; `Patterns` ≤ `MaxRules` |

### 2.3 Structure-aware fuzzing

Two options, and the first wave shows the cheap one is enough:

- **Typed arguments plus small builders in the harness.** Go's engine
  mutates each typed argument (`FuzzChainHashAgreement` takes the twelve
  record fields; `FuzzVerifyEgress` takes class, name, method, URL, skew,
  nonce; `fuzzTar()` turns headers into a tarball). No dependency; the
  engine still finds structure through coverage. Recommended default.
- **`github.com/AdaLogics/go-fuzz-headers`** (`GetStruct`, `GetString`
  from one byte slice). One small module, test-only, but it enters go.sum,
  `govulncheck` and the pinned-dependency review for a marginal gain over
  typed arguments. Not recommended until a harness needs a deep struct
  (the OpenAPI differential in wave 3 may; decide then).

### 2.4 Running it: `make fuzz`

```make
## fuzz: run every Fuzz* target for FUZZ_TIME each (default 30s). FUZZ_SHARDS=n
## FUZZ_SHARD=i runs the i-th of n slices (nightly runs three in parallel).
.PHONY: fuzz
fuzz: deps
	sh scripts/fuzz.sh
```

`scripts/fuzz.sh`: list packages with `go list ./...`, list targets per
package with `go test -list '^Fuzz' <pkg>` (the only reliable way to find
them; a grep misses build-tagged files), sort, take every
`FUZZ_SHARDS`-th target from `FUZZ_SHARD`, and for each run

```sh
go test -run '^$' -fuzz "^$name\$" -fuzztime="$FUZZ_TIME" -fuzzminimizetime=10s \
  -parallel "${FUZZ_PARALLEL:-4}" "./$pkg/"
```

A failing run leaves `<pkg>/testdata/fuzz/<Fuzz>/<hash>`; the script
collects those files into `fuzz-artifacts/`, prints the `go test -run`
line that replays each, and exits non-zero at the end (not at the first
failure). `FUZZ_RACE=1` adds `-race`. `TW_FUZZ_STRICT=1` is set by the
script, so a known gap counts as a finding in the nightly run and only the
local seed run is lenient.

The engine's corpus lives in `$(go env GOCACHE)/fuzz/<import path>/<Fuzz>/`
and is what makes a second run smarter than the first. CI should persist
it per shard with `actions/cache` keyed `fuzz-corpus-<shard>-<date>`
(restore the newest), separate from the Go build cache that ci.yml keeps
off on purpose.

### 2.5 Nightly job

Modelled on `v8-check` in `.github/workflows/nightly.yml`: its own job (not
a `suite` matrix entry, because a crash is a finding, not a failing suite),
`ubuntu-24.04`, `actions/setup-go` with `go-version-file: go.mod`, and
`issues: write`.

```yaml
  fuzz:
    if: github.event_name != 'pull_request'
    runs-on: ubuntu-24.04
    timeout-minutes: 60
    strategy:
      fail-fast: false
      matrix:
        shard: [0, 1, 2]
    permissions:
      contents: read
      issues: write
    steps:
      - uses: actions/checkout@<pinned>
      - uses: actions/setup-go@<pinned>
        with:
          go-version-file: go.mod
      - uses: actions/cache@<pinned>
        with:
          path: ~/.cache/go-build/fuzz
          key: fuzz-corpus-${{ matrix.shard }}-${{ github.run_id }}
          restore-keys: fuzz-corpus-${{ matrix.shard }}-
      - run: make fuzz FUZZ_TIME=120s FUZZ_SHARDS=3 FUZZ_SHARD=${{ matrix.shard }}
      - if: failure()
        uses: actions/upload-artifact@<pinned>
        with:
          name: fuzz-crashes-${{ matrix.shard }}
          path: fuzz-artifacts/
      - if: failure()
        env:
          GH_TOKEN: ${{ github.token }}
          RUN_URL: ${{ github.server_url }}/${{ github.repository }}/actions/runs/${{ github.run_id }}
        run: sh scripts/fuzz-issue.sh   # opens or updates the one `security` issue "nightly fuzz found a crash"
```

`scripts/fuzz-issue.sh` follows `scripts/v8-check.sh`: one issue, found by
title, updated with the run URL and the replay lines, closed by hand when
the reproducer is in `testdata/fuzz/` and the fix has landed. The job stays
green (the issue is the signal), like v8-check. Budget: 3 shards × 60 min
of a standard runner per night, 120 s per target, which at ~30 targets is
~20 min of fuzzing per shard plus builds.

### 2.6 ClusterFuzzLite and OSS-Fuzz

- **OSS-Fuzz** accepts projects of broad importance to open-source
  infrastructure; tailworks does not qualify today and would not control
  the schedule if it did. Not applicable.
- **ClusterFuzzLite** runs in GitHub Actions from a `.clusterfuzzlite/`
  directory (`Dockerfile` on `gcr.io/oss-fuzz-base/base-builder-go`,
  `build.sh` calling `compile_native_go_fuzzer` once per target,
  `project.yaml`). It gives libFuzzer's engine, corpus management, crash
  de-duplication, batch fuzzing on a schedule and **code-change fuzzing on
  PRs** (fuzz only what the PR touched), which the native nightly job does
  not. Costs: a Docker build per run (several minutes before any fuzzing),
  31 separate fuzzer binaries today, a second container image to pin and
  review (this repo pins every action by SHA), `mgmt`'s `modernc.org/sqlite`
  compiles but makes the image large, and sanitizers add nothing for pure
  Go. Recommendation: **not yet.** Land the native nightly job first (zero
  new trust); revisit when the target count passes ~50 or when the nightly
  corpus cache proves too weak. This is a `needs-decision` issue in §5.

### 2.7 Race-detector runs

`-race` fuzzing is roughly ten times slower but finds what the single-input
oracle cannot: the sbxnet proxy (intercept table, name table, flows), the
`NonceCache`, hostd's `auditLog` and the mgmt store are the concurrent
targets. The first wave ran `FuzzIntercept` under `-race` for 60 s (no
race). Plan: `FUZZ_RACE=1 make fuzz FUZZ_TIME=30s` weekly, as a fourth
nightly shard on Sundays.

### 2.8 Measuring corpus coverage

`go test -run '^Fuzz' -coverprofile` measures the seeds only; the engine's
corpus is not replayed by `-run`. `scripts/fuzz-cover.sh` copies
`$(go env GOCACHE)/fuzz/<pkg>/<Fuzz>/*` into a temporary
`testdata/fuzz/<Fuzz>/`, runs `go test -run "^$Fuzz$" -coverprofile`, and
removes the copy. Target: every function in §1 at ≥ 90 % statement coverage
from its harness's corpus; the report lists the functions below it. Review
quarterly, not nightly.

### 2.9 The JavaScript side

`hostd/gen/js` (the router `assets.js`, the platform wrapper, store shims)
and `js/packages` are tested with `node --test`; nothing property-based.
`fast-check` (MIT, one dev dependency) fits the same test runner. The two
targets worth it are in §5: the `_redirects`/`_headers` router (`fill()`,
`matchRedirect`, header application) against random paths and groups, and a
**cross-language differential**: Go's `compilePattern` emits a regex that
Go's `regexp` (RE2) and JS's `RegExp` must agree on for every path, which
the Go harness alone cannot check (it accepts `(?P<name>`, which JS does
not; today `compilePattern` emits `(?<name>`, so the two agree, and the
differential pins that).

### 2.10 Maintenance budget, honestly

- Writing: a harness is 100–200 lines and took about an hour each in this
  wave including the oracle design; the first run of each found one or two
  oracle mistakes before any real finding (§3 lists them). Budget two days
  for the twelve wave-2 harnesses.
- Running: zero marginal CI cost per PR (seeds already run); three standard
  runner-hours per night.
- Triage: a new harness yields one to three findings in its first week and
  then a trickle; most are Low or Info and cost an hour each to write up
  and fix. Someone owns the nightly issue, which otherwise rots in a week.
- Rot: a harness is a test, so an API change breaks the build, not the
  fuzzing. The hidden rot is a `TW_FUZZ_STRICT` gate nobody flips; the
  fix issues in §5 each end with flipping theirs.
- Realistic total: two to four hours a week for the first quarter, under an
  hour a week after.

## 3. First wave

Thirteen new files, nothing existing edited:

| File | Targets |
| --- | --- |
| `netd/sbxnet/fuzz_dns_test.go` | FuzzDNS, FuzzIntercept |
| `internal/publicspec/fuzz_canonicalpath_test.go` | FuzzCanonicalPath |
| `netd/publicip/fuzz_ssrf_test.go` | FuzzBlocked, FuzzAllowlistEntry, FuzzSpecialName |
| `internal/releasesig/fuzz_release_test.go` | FuzzVerify, FuzzVerifyMutated, FuzzParseAllowedSigners, FuzzExtractTarGz |
| `mgmt/fuzz_auditchain_test.go` | FuzzChainHashAgreement, FuzzCanonicalizeRaw |
| `hostd/bundle/fuzz_jsonc_test.go` | FuzzStripJSONC, FuzzUnpack, FuzzParse |
| `hostd/bundle/fuzz_assetrules_test.go` | FuzzParseRedirects, FuzzParseHeaders |
| `hostd/gen/fuzz_connect_test.go` | FuzzReadConnectLine, FuzzVerifyTicket, FuzzVerifyEgress |
| `internal/termsafe/fuzz_termsafe_test.go` | FuzzString, FuzzJSON |
| `internal/caps/fuzz_intersect_test.go` | FuzzIntersect |
| `internal/srcmap/fuzz_srcmap_test.go` | FuzzParseLookup |
| `internal/pages/fuzz_pages_test.go` | FuzzParseRoutesJSON, FuzzPatterns |
| `netd/fuzz_identityheaders_test.go` | FuzzStripIdentityHeaders (+ `TestIdentityHeadersSetByTailworksAreStripped`) |

Every file passed `go vet ./<pkg>/` and its seed-only run before fuzzing.
Campaigns ran on the audit machine (darwin/arm64, Go 1.27.5) with
`-parallel 4`, three at a time, 180 s for the top three targets and 60 s
otherwise, `-fuzzminimizetime=10s`. A run that stopped early on a finding
was re-run for its full budget after the harness learned the gap
(`TW_FUZZ_STRICT` gate), so every target had its budget of exploration
beyond the first finding. "Corpus" is the engine's interesting-input count
at the end.

| Target | Oracle (short) | Seeds | Budget | Wall | Execs | Corpus | Result |
| --- | --- | --- | --- | --- | --- | --- | --- |
| sbxnet FuzzDNS | answer well-formed; A records only in the pool and bound to a name | 11 | 180 s | 190 s | 12,166,960 | 110 | pass |
| sbxnet FuzzIntercept | accepted ⇒ parseAddr accepts and Lookup resolves it; refused ⇒ nothing registered | 33 | 60 s | 2 s, then 63 s | 124,899 | 229 | **FZ-09** (`..`, `0..`), then pass |
| sbxnet FuzzIntercept `-race` | same, race detector on | 33 | 60 s | 16 s, then 65 s | 34,666 | 258 | FZ-09 variant; no race |
| publicspec FuzzCanonicalPath | differential vs net/url and path.Clean; round trip; idempotent; route containment | 33 | 60 s | <1 s, then 62 s | 7,761,479 | 249 | **FZ-08** (`//`), then pass |
| publicip FuzzBlocked | reference prefix table; IPv4-mapped parity; NAT64/6to4/compat embeddings refused | 35 | 180 s | 184 s | 49,163,540 | 43 | pass; **FZ-01** at seed level (logged) |
| publicip FuzzAllowlistEntry | ParseAllowlist/SplitEntryPort/AllowsPort/NamesPort agree on the destination the entry names | 24 | 60 s | 2 s, then 62 s | 1,496,026 | 263 | **FZ-10** (`%zone`), then pass |
| publicip FuzzSpecialName | reference rule for special-use and numeric TLDs | 14 | 60 s | 60 s | 11,836,705 | 113 | pass |
| releasesig FuzzExtractTarGz | nothing created or resolved outside the target; sentinel intact; only files, dirs, symlinks | 11 | 180 s | 186 s | 31,071 | 70 | pass; **FZ-04** at seed level (logged) |
| releasesig FuzzVerify | random armored input never verifies | 4 | 60 s | 60 s | 10,326,249 | 167 | pass |
| releasesig FuzzVerifyMutated | any byte change to a valid signature or its message is refused | 27 | 60 s | 60 s | 2,834,911 | 70 | pass |
| releasesig FuzzParseAllowedSigners | never panics; parsed keys are 32 bytes | 4 | 60 s | 62 s | 4,063,902 | 118 | pass |
| mgmt FuzzChainHashAgreement | hostd `ChainHash` = mgmt `HashRecord`; canonical forms byte-equal; mutation changes the hash | 7 | 60 s | 73 s | 200,223 | 282 | pass |
| mgmt FuzzCanonicalizeRaw | idempotent; whitespace-insensitive; hash is 64 hex | 6 | 60 s | 65 s | 486,592 | 329 | pass |
| bundle FuzzStripJSONC | differential vs hujson.Standardize | 19 | 60 s | 72 s | 1,126,297 | 498 | pass; **FZ-02** at seed level (logged) |
| bundle FuzzUnpack | safe relative paths; Pack∘Unpack identity | 3 | 60 s | 63 s | 7,442 | 13 | pass |
| bundle FuzzParse | never panics; valid workload name and tier; no `__TW` names | 5 | 60 s | 62 s | 1,512,880 | 401 | pass |
| bundle FuzzParseRedirects | compiled regex compiles and is anchored; statuses and rewrite targets valid; no line breaks | 12 | 60 s | 4 s, then 71 s | 495,749 | 215 | **FZ-06** (invalid UTF-8), then pass |
| bundle FuzzParseHeaders | same for header rules; ≤ MaxHeaderRules; names valid | 6 | 60 s | 3 s, then 75 s | 727,943 | 276 | FZ-06 (invalid UTF-8, then an embedded CR), then pass |
| gen FuzzReadConnectLine | never over-reads past the newline; ≤ MaxConnectLine | 6 | 60 s | 113 s (incl. build) | 669,778 | 40 | pass |
| gen FuzzVerifyTicket | own ticket verifies within the window; any mutation, other key or expiry refused | 5 | 60 s | 9 s (harness bug), then 70 s | 367,831 | 27 | pass |
| gen FuzzVerifyEgress | own MAC verifies iff in the skew window and complete; sibling, other URL/method, mutated MAC, replayed nonce refused | 3 | 60 s | 62 s | 804,936 | 51 | pass |
| termsafe FuzzString | output clean (no C0/DEL/C1/bidi/separators/invalid UTF-8), fixed point, CheckName ⇔ identity | 15 | 60 s | 2 s, then 62 s | 3,426,751 | 267 | **FZ-11** (`Text`), **FZ-12** (raw TAB), then pass |
| termsafe FuzzJSON | valid JSON stays valid with the same value; DEL/C1/bidi escaped; fixed point | 8 | 60 s | 7 s (harness bug), then 61 s | 2,131,293 | 508 | pass |
| caps FuzzIntersect | result ⊆ grant under a narrowing relation; empty lim = identity; non-object lim = nothing; re-narrowing never widens | 9 | 60 s | 60 s | 9,220,221 | 607 | pass; **FZ-05** at seed level |
| srcmap FuzzParseLookup | never panics; positions 1-based; source and name exist in the map; MapStack keeps line structure | 9 | 60 s | 61 s | 3,127,636 | 444 | pass |
| pages FuzzParseRoutesJSON | ≤ MaxRules; every pattern starts with `/` | 6 | 60 s | 60 s | 8,098,424 | 550 | pass |
| pages FuzzPatterns | deterministic, sorted, deduplicated, ≤ MaxRules | 2 | 60 s | 60 s | 6,853,249 | 117 | pass |
| netd FuzzStripIdentityHeaders | no identity header survives under any casing; verdict casing-independent; every header tailworks sets is stripped | 59 | 60 s | 66 s | 951,824 | 268 | pass; **FZ-07** from the companion test |

Harness mistakes found and fixed during the wave, for the next author:

- A `tar.Header{Size: 1 << 40}` seed made the builder allocate 1 TiB: the
  seed run was OOM-killed after 39 s. Builders must not materialise what
  they only need to declare.
- On macOS, `t.TempDir()` is under `/var`, a symlink to `/private/var`;
  compare resolved paths against the resolved target directory.
- `VerifyTicket` bounds a ticket at 256 bytes; the positive oracle must not
  expect an over-long trace ID to verify.
- `json.Unmarshal` into `any` fails on a 300-digit number; an equality
  oracle for JSON must decode with `UseNumber`. The nodecert harness,
  written later, missed it: the nightly run found `lim` `1E700` (valid
  JSON, beyond float64) and its round-trip check failed although Sign and
  Decode returned the bytes unchanged (#1153; caps decodes with
  `UseNumber`, so the product was right).
- A zoned IPv6 literal (`fe80::1%eth0`) is stored zone-less by
  `netip.PrefixFrom` and a zoned destination never matches a prefix (FZ-10).
- An absolute-form or scheme-only request target (`http://h`, `A:`) has an
  empty `u.Path`, for which `CanonicalPath` rightly returns `/` (RFC 9112
  §3.2.2); the "returned path equals `u.Path`" and round-trip oracles need
  that one exception.

## 4. Findings

Severity follows SECURITY.md (Critical/High go to a private advisory). No
finding is Critical or High, and no fuzz target found a panic, so nothing
is withheld. Verdicts: CONFIRMED = reproduced by a seed or a saved input.

### FZ-01 · Medium · CONFIRMED · B11 — the SSRF guard allows Azure's wire server 168.63.129.16

- Evidence: `netd/publicip/publicip.go:19` `blockedNets` lists reserved,
  tailnet and translated ranges and the stdlib predicates; 168.63.129.16 is
  a public address, so no range catches it. `Blocked(168.63.129.16) == ""`
  and `Blocked(::ffff:168.63.129.16) == ""` (seed run of FuzzBlocked, which
  keeps it in `knownGaps`).
- Impact: on an Azure host, a Worker or container with internet egress
  reaches the wire server (goal state, extension protected settings,
  certificates). The other three metadata services the reference table
  lists are already refused: 169.254.169.254 and 169.254.170.2 by
  `IsLinkLocalUnicast`, 100.100.100.200 by 100.64.0.0/10, fd00:ec2::254 by
  `IsPrivate`.
- Fix: add `168.63.129.16/32` to `blockedNets` with a comment, and group the
  cloud metadata addresses explicitly so the next one is obvious. Move the
  address from `knownGaps` into `mustBlock` in the harness.

### FZ-02 · Low · FIXED (#922) · B4 — hostd's JSONC stripper accepts what the CLI's hujson refuses

- Evidence: `hostd/bundle/bundle.go:635` `StripJSONC`. `TW_FUZZ_STRICT=1 go
  test -run '^FuzzStripJSONC$' ./hostd/bundle/` fails on three seeds:
  `[,]` → `[]`, `{,}` → `{}`, and `{"a":1}//` (a line comment at EOF
  without a newline), all refused by `hujson.Standardize`.
- Impact: `tailworks.jsonc` and `wrangler.jsonc` are parsed by hujson in the
  CLI (schema check) and by `StripJSONC` in hostd and mgmt. Two parsers for
  one format is the precondition for a config that reads one way at deploy
  and another at run; today the differences are leniencies, not
  reinterpretations, so Low.
- The split is already there: mgmt standardizes the same files with hujson
  (`mgmt/bundle.go:139, 182, 237`), as does the CLI's schema check
  (`schema/schema.go:72`), while hostd and several CLI readers go through
  `bundle.UnmarshalJSONC` (`cmd/tw/wranglercfg.go:63`, `cmd/tw/types.go:137`,
  `cmd/tw/app.go:193`). So today a bundle mgmt accepts can hold a config
  hostd reads, or refuses, differently.
- Fix options are a decision (§5): implement `UnmarshalJSONC` with
  `hujson.Standardize` (already imported by mgmt, schema, internal/policy
  and cmd/tw; hostd would be the only new importer) and delete
  `StripJSONC`; or tighten `StripJSONC` (refuse a leading comma, require a
  newline after a line comment) and keep the differential as the guard.
  Either way, flip the gate to strict.
- Fixed on `fix-jsonc-hujson-922` (2026-12-12), option (a) as decided on
  #922: `hostd/bundle/jsonc.go` `StandardJSON` and `UnmarshalJSONC` parse
  with hujson, `StripJSONC` is gone, and `FuzzUnmarshalJSONC` is the strict
  conformance check (hostd reads exactly what hujson reads; the three
  inputs are its committed corpus). Found on the way: hujson's parser
  recurses once per nesting level, about 1 KiB of stack each, and dies with
  a fatal stack overflow at a million `[`, while its syntax tree costs some
  200 times the input; so `StandardJSON` refuses a document over 1 MiB or
  100k `[`/`{` bytes before parsing. mgmt's own hujson calls on bundle
  configs (`mgmt/bundle.go`, `placement_service.go`, `queues.go`,
  `servicebind.go`, and `nodecron.go` and `approverspreflight.go`, found
  in the fix) had no such bound: a tailworks.jsonc of a million `[` killed
  mgmt at the deploy. Fixed on `fix-mgmt-jsonc-bounds-1062` (#1062,
  2026-12-13): they all call `StandardJSON`, a config past its bounds is
  refused `400 bad_bundle`, and `FuzzBundleReaders` checks that mgmt
  refuses every config hostd's reader refuses.

### FZ-03 · Info · CONFIRMED · B9 — releasesig.Verify ignores bytes after the signature blob

- Evidence: `internal/releasesig/releasesig.go:153–173`: after `sigBlob :=
  r.str()` the reader's remaining length is never checked, so an armored
  signature with trailing data inside the SSHSIG body verifies.
- Impact: none on authenticity (the signature still covers the whole
  message) and none on the pinned-key check; it only makes the format
  looser than OpenSSH's.
- Fix: refuse trailing data after `sigBlob` (one check). FuzzVerifyMutated
  asserts this in strict mode today; the fix drops the gate.

### FZ-04 · Info · CONFIRMED · B9 — ExtractTarGz detects a symlink chain only after creating it

- Evidence: `internal/releasesig/extract.go:87–106`. The entries `s -> .`
  and `x -> s/..` pass the lexical check; the post-extraction
  `root.Stat(l)` then fails (`statat x: path escapes from parent`) and
  `ExtractTarGz` returns an error, but `x`, which resolves to the parent of
  the target directory, stays on disk. Seed #5 of FuzzExtractTarGz in
  strict mode.
- Impact: none today: both callers extract into a staging directory they
  remove on any error (`cmd/tw/upgrade.go:423`, `hostd/upgrade.go:108`) and
  nothing reads the tree after a failure.
- Fix: on error, remove the partial tree inside `ExtractTarGz` (or document
  the contract that callers must), and keep the harness's resolved-path
  oracle strict.

### FZ-05 · Low · CONFIRMED · B3 — caps.Intersect is not idempotent for an array lim

- Evidence: `internal/caps/caps.go:55–73`. With grant
  `{"tools":["a","b","c"]}` and lim `[{"tools":["a"]},{"tools":["c"]}]`,
  `Intersect` gives `[{"tools":["a"]},{"tools":["c"]}]`; applying the same
  lim again gives `[{"tools":["a"]},{"tools":[]},{"tools":["c"]}]`: each
  value is intersected with each alternative, so `{"tools":["a"]} ∩
  {"tools":["c"]}` contributes an empty-but-valid sibling. Seed #2 of
  FuzzIntersect (the harness now asserts re-narrowing never widens and is
  bounded by granted × alternatives).
- Impact: the result is still a narrowing (nothing is granted that was not),
  and netd applies `Intersect` once per request (`netd/ingress.go:83`), so
  there is no exposure today. A future caller that composes lims (a
  grandchild's lim against a narrowed parent) would get value counts that
  grow with every generation and a value set that depends on how many
  times it was applied.
- Fix: make `Intersect` a proper meet: after intersecting, drop any value
  that is a narrowing of another retained value (or intersect each grant
  with the union of alternatives, keeping one value per grant). Then assert
  idempotence in the harness.

### FZ-06 · Low · CONFIRMED · B4 — asset rules accept control bytes and invalid UTF-8

- Evidence: `hostd/bundle/assetrules.go:108` (`ParseRedirects`) and `:166`
  (`ParseHeaders`) split on whitespace and lines, so a NUL, ESC or any
  other C0 byte except CR/LF, and any invalid UTF-8, survives into a
  rule's path, destination or header value; `ParseHeaders` trims only a
  trailing CR (assetrules.go:171), so an embedded one stays. Saved inputs:
  `/\x80 /`, a `_headers` path `/\xc4` and a header value `0\r0`; seed
  `/x\x00 /y`.
- Impact: tenant-only. The router (`hostd/gen/js/assets.js:171`,
  `:157`) hands the value to the Fetch `Headers` API, which refuses NUL, so
  the matching path answers 500; invalid UTF-8 becomes U+FFFD in the JSON
  config, so the rule matches a different path than the file names. In both
  cases `tw deploy` said nothing.
- Fix: in both parsers, refuse bytes `< 0x20`, `0x7f` and invalid UTF-8 in
  any field with the line number; the harness's `logControl` and UTF-8
  checks become fatal.

### FZ-07 · Low · CONFIRMED · B8 — identity-header stripping knows underscore spellings for `tw` headers only

- Evidence: `netd/ingress.go:126` `isIdentityHeader` has prefixes `x_tw_`
  and `tw_` next to `x-tw-` and `tw-`, but `Tailscale_User_Login`,
  `Tailnet_Assertion`, `X_Real_IP`, `True_Client_IP`, `Proxy_Authorization`,
  `X_Forwarded_For` and `CF_Connecting_IP` are not stripped
  (`TestIdentityHeadersSetByTailworksAreStripped` logs each).
- Impact: a workload that folds header names into environment-style keys
  (a CGI-style container behind netd: `HTTP_TAILSCALE_USER_LOGIN`) would
  read a client-supplied value for a header netd meant to own. Workers read
  headers by exact name and are unaffected. The existing `x_tw_` rule shows
  the risk was already accepted as real for the `tw` family.
- Fix: fold `_` to `-` once (`strings.ReplaceAll(strings.ToLower(k), "_",
  "-")`) before matching, and drop the duplicated `x_tw_`/`tw_` entries.
  The companion test then asserts the underscore spelling for every header
  in its list.

### FZ-08 · Low · CONFIRMED · B8 — CanonicalPath accepts the path `//`

- Evidence: `internal/publicspec/publicspec.go:331–337`. For `p == "//"`
  the trailing-slash trim yields `/`, which `path.Clean` leaves unchanged,
  so the only all-slash path passes the "no doubled slashes" check the
  doc comment promises. Saved input `//`; `url.ParseRequestURI("//")`
  gives `Path == "//"` with no host, so the request line `GET // HTTP/1.1`
  reaches it. `///` and `/a//` are refused.
- Impact: the app receives `//`, which it may read as `/` (ledger H21's
  concern: netd and the app disagreeing on a path); route matching treats
  it as under `/`. Low: one path, no route prefix other than `/` matches it.
- Fix: refuse `strings.Contains(p, "//")` explicitly before the clean
  check (one line), as the doc already states; flip the harness gate.

### FZ-09 · Info · CONFIRMED · B1 (tenant's own container) — Intercept accepts addresses the resolver can never answer

- Evidence: `netd/sbxnet/sbxnet.go:212` `parseAddr` trims one trailing dot
  and lowercases, and refuses only `/`, space and tab, so `..` registers
  host `.`, `0..` registers `0.`, and `a\b` registers a backslash;
  `Lookup` (`sbxnet.go:291`) trims a trailing dot, refuses an empty name
  and any backslash, and so never resolves them. Saved inputs `..` and
  `0..`.
- Impact: a misconfigured intercept is accepted and silently unreachable
  instead of being refused at start; no boundary is crossed.
- Fix: validate the host as a DNS name in `parseAddr` (trim all trailing
  dots, refuse `\`, require non-empty labels of `[a-z0-9-_]`, allow the
  `*.` prefix) so the error surfaces at `Intercept`.

### FZ-10 · Info · CONFIRMED · B11 — a zoned IPv6 literal in an allowlist is accepted with the zone dropped

- Evidence: `netd/publicip/publicip.go:125–126`: `netip.ParseAddr` accepts
  `fe80::1%eth0`, `netip.PrefixFrom` stores it without the zone, and
  `EntryPortOK` (ports.go:72) checks only the port. Saved input
  `0:100::1%0`.
- Impact: the tenant wrote a zone (meaningless off-host) and the entry
  allows the unzoned address; a zoned destination never matches any
  prefix, so flows are refused, which is the safe direction.
- Fix: refuse a zone in `EntryPortOK` and `ParseAllowlist` so `tw deploy`
  reports it.

### FZ-11 · Low · CONFIRMED · B1 → operator (invariant I5) — termsafe.Text passes invalid UTF-8 through when a newline splits a multibyte sequence

- Evidence: `internal/termsafe/termsafe.go:38–41`: `Text`'s fast path is
  `clean(strings.ReplaceAll(s, "\n", ""), true)`, a check on a different
  string than the one it returns. Saved input `"\xd0\n\x9f"`: with the
  newline removed the bytes form U+041F, a safe rune, so `Text` returns the
  original, whose bytes are a truncated sequence, a newline and a lone
  0x9f. Replace 0x9f with 0x9b and the output carries a raw CSI byte;
  `String` and `Line` escape the same bytes as `\xd0` and `\x9b`.
- Impact: `Text` renders error messages and their lines in `tw`
  (`cmd/tw/main.go:304, 306`), which can carry tenant or bundler text. In a
  UTF-8 terminal a lone 0x9b shows as U+FFFD; in 8-bit mode it is CSI, the
  case the package comment lists as a threat. Low.
- Fix: give `clean` a `keepLF` flag (or check each line with `clean(l,
  true)`) so the fast path examines the bytes it returns; then
  `TW_FUZZ_STRICT` is the default for FuzzString.

### FZ-12 · Low · CONFIRMED · B1 → operator (invariant I5) — termsafe.String leaves a raw TAB after a non-ASCII rune

- Evidence: `internal/termsafe/termsafe.go:93–112`: `clean` takes `keepTab`
  but hands any string with a byte ≥ 0x80 to `cleanUTF8`, which has no such
  parameter and treats TAB as clean (line 109), so the fast path returns
  the input unchanged. Saved input `"ª\t"`: `String("a\t")` is `a\t`
  (escaped) but `String("ª\t")` keeps the raw TAB; `CheckName` refuses
  both.
- Impact: `String` renders tenant and internet strings in `tw`'s tables and
  single-line output; a raw TAB moves to the next column, which is why
  `String` escapes TAB where `Line` keeps it. New names pass `CheckName`,
  so the exposure is text that is not a name (notes, public request paths,
  one-line console output) that also holds a non-ASCII rune. Low.
- Fix: give `cleanUTF8` the `keepTab` parameter and use it; add `"ª\t"` to
  `TestString`; then the raw-TAB gate and the CheckName branch in the
  harness go.

### FZ-13 · Low · FIXED (#1047) · B8 — a client Connection token deletes netd's stamped identity headers before hostd

- Evidence: `netd/public_serve.go` `servePublic` strips the client's identity
  headers and stamps `CF-Connecting-IP`, `X-Forwarded-For`,
  `X-Forwarded-Proto`, `x-tw-cf` and `x-tw-object` (CONTRACT steps 3–4),
  then hands the request to `UnixUpstream` (`netd/ingress.go`), an
  `httputil.ReverseProxy`. Its `removeHopByHopHeaders` (Go 1.27.5
  `net/http/httputil/reverseproxy.go:662`) deletes every header the
  client's `Connection` header names (RFC 7230 §6.1), after the stamping,
  and `KeepForwarded` restores only `X-Forwarded-*`. `go test -run
  '^TestPublicIngressProps$' -v ./netd/` logs gap
  `connection-token-deletes-stamped` on 85 of 417 cases (regression cases
  `conn-names-cf`, `conn-names-object`, `conn-names-client-ip`,
  `ws-conn-names-cf`); `TW_FUZZ_STRICT=1` fails on it.
- Impact: `Connection: x-tw-cf` (or `x-tw-object`, or `CF-Connecting-IP`)
  reaches hostd without that header. hostd refuses the first two
  (`no_identity`, `unknown_object`: self-inflicted failures);
  `CF-Connecting-IP` has no such check, so the workload sees a public
  request without the Cloudflare-compatible client-IP header
  (`X-Forwarded-For` and `cf.tailscale.requester.ip` still carry it). The
  tailnet path shares the proxy, so a caller can drop its own cf blob.
  Nothing can be injected, only removed: Low.
- Fix: a `KeepIdentity(pr)` beside `KeepForwarded` in `UnixUpstream`'s
  `Rewrite` copies `HeaderCF`, `HeaderObject` and `CF-Connecting-IP` from
  `pr.In` (always netd's value, set after the client's copies are
  stripped) to `pr.Out`; then the gate in the harness goes. Issue #1031.
- Fixed in #1047 (2026-12-13), as proposed: `KeepIdentity` in
  `netd/ingress_identity.go`, called from `UnixUpstream`'s `Rewrite`; the
  harness gate is gone, the regression cases stay.

### FZ-14 · Low · FIXED (#1047) · B8 — isUpgrade is broader than RFC 7230, so plain requests get the upgrade treatment or a 403

- Evidence: `netd/public_serve.go` `isUpgrade` is true for any non-empty
  `Upgrade:` header or any `Connection` token that `strings.TrimSpace` +
  `strings.EqualFold` reads as `upgrade`. The proxy (`httputil.upgradeType`,
  `reverseproxy.go:815`) and the upstream need the `Connection: upgrade`
  token (ASCII whitespace and case) and the `Upgrade` header both, and
  otherwise delete them as hop-by-hop, so the upstream gets a plain
  request. Gap `upgrade-decision` on 129 of 417 cases (regression cases
  `upgrade-no-connection`, `upgrade-no-connection-plain`,
  `connection-upgrade-no-upgrade`, `connection-upgrade-empty-upgrade`,
  `nbsp-upgrade`, the last with a U+00A0-padded token); `TW_FUZZ_STRICT=1`
  fails on it.
- Impact: on an Upgrade route such a request is forwarded as plain but
  without the request `Timeout`, bounded only by `UpgradeLifetime`
  (3600 s default); off an Upgrade route it is refused 403
  `upgrade_not_allowed` though it could never have upgraded. The
  disagreement is one-way (netd is the stricter side), so no upgrade
  reaches the upstream unpoliced. Low.
- Fix: make `isUpgrade` the RFC 7230 test the proxy uses
  (`httpguts.HeaderValuesContainsToken(Connection, "Upgrade") && Upgrade !=
  ""`) and update the CONTRACT line in `netd/public.go`; then the two gates
  in the harness go. Issue #1032.
- Fixed in #1047 (2026-12-13), as proposed: `isUpgrade` is
  `httpguts.HeaderValuesContainsToken(Connection, "Upgrade") && Upgrade != ""`;
  the CONTRACT line and `docs/public-ingress.md` state the rule; both
  harness gates are gone, the regression cases stay.

### FZ-15 · Info · FIXED (#1182) · registry → hostd, mgmt — ParseManifest takes an index labelled as an image manifest

- Evidence: `internal/oci/oci.go` `ParseManifest` chose between the index
  and image manifest checks with `IsIndex`, which is also true for a
  document that has `manifests` and no `config`, whatever its `mediaType`.
  So `{"schemaVersion":2,"mediaType":"application/vnd.docker.distribution.manifest.v2+json","manifests":[…]}`
  parsed as an index whose `MediaType` says image manifest. The nightly run
  of 2026-12-25 found it (`FuzzParseManifest/5ff74dd840e93116`, "IsIndex
  but mediaType …"). The reverse had the same cause and no oracle: an
  image manifest with a `config` that also lists `manifests` was accepted.
- Impact: tailworks reads such a document one way (by its fields) and a
  client that goes by the media type reads it another way, the ambiguity
  behind CVE-2021-41190. The registry would store and serve it under the
  wrong type. Content is still verified by digest, and a push must still
  own everything the document references, so no wrong content or
  cross-tenant read follows: Info.
- Fix (#1182): the media type (the document's, else the Content-Type, else
  inferred from the fields) names the kind, and a document whose fields
  don't fit it is refused. The harness checks both directions, fatally,
  and the crashing input is a committed seed.

Observations, not findings:

- The #951 property test also sends chunked bodies with trailers named like
  identity headers: an announced trailer *name* reaches the upstream (the
  proxy clones `req.Trailer` before the body is read) but never the
  client's value, and `TE: trailers` is forwarded on purpose (Go issue
  21096). Neither is a finding.

- The nightly run of 2026-12-23 failed `FuzzV1Spec/ebb1ff1ac65d9038` with a
  panic in the harness, not in mgmt (#1182): after a request that can store a
  webhook, the harness resets it, and it put the already unescaped tenant id
  (`%00`, a NUL byte) back into the URL. It now escapes the id. The input is
  a committed seed, and an inline seed names the operation.
- `mgmtapi.ChainHash` (`hostd/mgmtapi/client.go:595`) returns `""` when
  canonicalization fails; mgmt then refuses the record ("kind and hash are
  required"). hostd's `auditLog` counts drops by reason, but this path is
  worth a unit test under invariant I4 rather than a fuzz target.
- `VerifyTicket` splits on `.`, so a trace ID containing a dot can never be
  ticketed; trace IDs are hex, so unreachable, and the harness documents it.
- `hostd/bundle.Unpack` fuzzes at ~120 execs/s (tar round trip per input);
  acceptable, but its budget should be the longest in the nightly shard.

## 5. Issue drafts

Filed 2026-12-12 as #921–#953 (label `audit-2026-12`; tracking #855), in the order below.


Labels: 31 drafts; `security` 6, `bug` 4, `enhancement` 21; `agent-ready`
29, `needs-decision` 2. Every draft carries `audit-2026-12`.

### Add Azure's wire server 168.63.129.16 to the SSRF guard (FZ-01)
- Workstream: fuzzing
- Severity: Medium · Verdict: CONFIRMED · Boundary: B11
- Evidence: netd/publicip/publicip.go:19 — `blockedNets` has no public metadata address; netd/publicip/fuzz_ssrf_test.go — `knownGaps` holds 168.63.129.16/32 and the seed run logs `Blocked(168.63.129.16) = allowed`
- Already known: no
- What to change: add `168.63.129.16/32` to `blockedNets` under a "cloud metadata" comment; move the prefix from `knownGaps` to `mustBlock` in the harness; add a `TestBlocked` case; mention it in docs/security-model.md's SSRF list
- Done when: `TW_FUZZ_STRICT=1 go test ./netd/publicip/` passes with the prefix in `mustBlock` and `knownGaps` empty; `TestBlocked` covers 168.63.129.16 and ::ffff:168.63.129.16
- Suites to run: `make lint test`; `make e2e-public` if available
- Labels: audit-2026-12, security, agent-ready

### Unify JSONC parsing: hostd's StripJSONC diverges from the CLI's hujson (FZ-02)
- Workstream: fuzzing
- Severity: Low · Verdict: CONFIRMED · Boundary: B4
- Evidence: hostd/bundle/bundle.go:635 — hand-rolled stripper accepts `[,]`, `{,}`, `{"a":1}//`; hostd/bundle/fuzz_jsonc_test.go — `TW_FUZZ_STRICT=1 go test -run '^FuzzStripJSONC$' ./hostd/bundle/` fails on three seeds
- Already known: no
- What to change: (a) implement `UnmarshalJSONC` via `hujson.Standardize` and delete `StripJSONC`, or (b) tighten `StripJSONC` to refuse a leading comma and require a newline after a line comment; in both cases make the strict differential the default in the harness
- Done when: `TW_FUZZ_STRICT=1 go test -run '^FuzzStripJSONC$' ./hostd/bundle/` passes and the gate is removed; existing bundle and mgmt config tests pass
- Suites to run: `make lint test`; `make e2e-compat` (wrangler config is parsed through this path)
- Labels: audit-2026-12, security, needs-decision
- Decision needed: (a) one parser, hujson, everywhere: no more divergence by construction (mgmt and schema already use it; hostd is the only new importer), slightly stricter than today for existing configs; (b) keep the hand-rolled stripper and tighten it: no dependency change for hostd, but the differential must stay as the guard and any future hujson change can reopen a gap. Recommendation: (a). Meanwhile the harness logs the divergence on every seed run.

### releasesig.Verify should refuse trailing data in the SSHSIG body (FZ-03)
- Workstream: fuzzing
- Severity: Info · Verdict: CONFIRMED · Boundary: B9
- Evidence: internal/releasesig/releasesig.go:172 — after `sigBlob := r.str()` nothing checks `r` is exhausted
- Already known: no
- What to change: add a `rest()` check on the reader and return an error on trailing bytes; drop the FZ-03 gate in FuzzVerifyMutated so the trailing-byte check is unconditional
- Done when: `TW_FUZZ_STRICT=1 go test -run '^FuzzVerifyMutated$' ./internal/releasesig/` passes without the gate
- Suites to run: `make lint test`; `make e2e-upgrade`
- Labels: audit-2026-12, enhancement, agent-ready

### ExtractTarGz: remove the partial tree when an archive is refused (FZ-04)
- Workstream: fuzzing
- Severity: Info · Verdict: CONFIRMED · Boundary: B9
- Evidence: internal/releasesig/extract.go:100–106 — the post-check refuses `x -> s/..` after creating it; internal/releasesig/fuzz_release_test.go seed #5 in strict mode — `symlink out/x resolves outside the target directory`
- Already known: partially: the code comment at extract.go:100 describes the chain and relies on the caller to discard the tree (cmd/tw/upgrade.go:423, hostd/upgrade.go:108 do)
- What to change: on any error, `os.RemoveAll(dir)` inside `ExtractTarGz` (it created `dir`), and say so in its doc comment; make the harness's resolved-path oracle unconditional (drop the FZ-04 gate)
- Done when: `TW_FUZZ_STRICT=1 go test -run '^FuzzExtractTarGz$' ./internal/releasesig/` passes and the gate is removed
- Suites to run: `make lint test`; `make e2e-upgrade`; `make e2e-tw-upgrade`
- Labels: audit-2026-12, enhancement, agent-ready

### caps.Intersect: make the capability meet idempotent (FZ-05)
- Workstream: fuzzing
- Severity: Low · Verdict: CONFIRMED · Boundary: B3
- Evidence: internal/caps/caps.go:55–73 — each grant × each alternative, so re-applying a lim adds `{"tools":[]}` siblings; internal/caps/fuzz_intersect_test.go seed #2 (comment at the re-narrowing oracle)
- Already known: no
- What to change: after collecting `vals`, drop any value that is a narrowing of another retained value (reuse the harness's `narrows` relation in the package), or intersect each grant with the union of the alternatives; document the rule in the package comment; drop the FZ-05 gate so the harness always asserts `Intersect(Intersect(g, lim), lim) == Intersect(g, lim)`
- Done when: `TW_FUZZ_STRICT=1 go test -run '^FuzzIntersect$' ./internal/caps/` passes without the gate, and after 60 s of fuzzing; existing caps and netd tests pass
- Suites to run: `make lint test`; `make e2e-placement`
- Labels: audit-2026-12, bug, agent-ready

### Asset rules: refuse control bytes and invalid UTF-8 at parse time (FZ-06)
- Workstream: fuzzing
- Severity: Low · Verdict: CONFIRMED · Boundary: B4
- Evidence: hostd/bundle/assetrules.go:108, 166, 171 — fields are whitespace-split, only a trailing CR is trimmed, nothing checks bytes; hostd/gen/js/assets.js:157, 171 — values go to the Fetch Headers API; saved inputs `/\x80 /`, `/\xc4`, `/\n 0:0\r0`, seed `/x\x00 /y`
- Already known: no
- What to change: in `ParseRedirects` and `ParseHeaders`, refuse any field with a byte `< 0x20`, `0x7f` or invalid UTF-8, with the `_redirects:<n>` / `_headers:<n>` line in the error; make `logControl` and the UTF-8 checks in hostd/bundle/fuzz_assetrules_test.go fatal and drop the gate
- Done when: `TW_FUZZ_STRICT=1 go test -run '^FuzzParse(Redirects|Headers)$' ./hostd/bundle/` passes without the gate; a unit test shows the line-numbered error
- Suites to run: `make lint test`; `make e2e-compat` (assets)
- Labels: audit-2026-12, bug, agent-ready

### Strip underscore spellings of every identity header, not only tw-* (FZ-07)
- Workstream: fuzzing
- Severity: Low · Verdict: CONFIRMED · Boundary: B8
- Evidence: netd/ingress.go:126 — `x_tw_`, `tw_` prefixes exist, no `_` rule for `tailscale-`, `tailnet-assertion`, `x-real-ip`, `true-client-ip`, `proxy-authorization`, `x-forwarded-`, `cf-`; netd/fuzz_identityheaders_test.go — `TestIdentityHeadersSetByTailworksAreStripped` logs each
- Already known: partially: the `x_tw_`/`tw_` entries show the underscore case was considered for one family
- What to change: in `isIdentityHeader`, lowercase and replace `_` with `-` once before matching; delete the `x_tw_`/`tw_` entries; in the companion test, assert the underscore spelling for every name (remove the `switch`)
- Done when: `TW_FUZZ_STRICT=1 go test -run 'IdentityHeaders' ./netd/` passes with the assertion for all names and the gate removed; `security/attacks` ingress tests pass
- Suites to run: `make lint test`; `make e2e-public` if available
- Labels: audit-2026-12, security, agent-ready

### CanonicalPath must refuse the path `//` (FZ-08)
- Workstream: fuzzing
- Severity: Low · Verdict: CONFIRMED · Boundary: B8
- Evidence: internal/publicspec/publicspec.go:331–337 — trim-then-Clean lets `//` through; internal/publicspec/fuzz_canonicalpath_test.go — saved input `//`, gate comment
- Already known: no
- What to change: add `if strings.Contains(p, "//") { return "", errors.New("non-canonical path (doubled slashes)") }` before the Clean check; add `//` and `///` to `TestCanonicalPath`; drop the FZ-08 gate in the harness
- Done when: `TW_FUZZ_STRICT=1 go test -run '^FuzzCanonicalPath$' ./internal/publicspec/` passes without the gate
- Suites to run: `make lint test`; `make e2e-public` if available
- Labels: audit-2026-12, security, agent-ready

### sbxnet.Intercept: validate the host name so unreachable intercepts fail at registration (FZ-09)
- Workstream: fuzzing
- Severity: Info · Verdict: CONFIRMED · Boundary: B1
- Evidence: netd/sbxnet/sbxnet.go:212 — `parseAddr` trims one dot, allows `\`; sbxnet.go:291 — `Lookup` refuses the result; saved inputs `..`, `0..`
- Already known: no
- What to change: in `parseAddr`, after lowercasing, trim all trailing dots, refuse `\`, require `[a-z0-9-_.]` labels with no empty label (allowing a leading `*.`); make the harness's Lookup oracle unconditional
- Done when: `TW_FUZZ_STRICT=1 go test -run '^FuzzIntercept$' ./netd/sbxnet/` passes without the gate; `TestIntercept*` cover `..` and `a\b`
- Suites to run: `make lint test`; `make e2e-compat` (containers)
- Labels: audit-2026-12, bug, agent-ready

### Allowlist entries: refuse IPv6 zones (FZ-10)
- Workstream: fuzzing
- Severity: Info · Verdict: CONFIRMED · Boundary: B11
- Evidence: netd/publicip/publicip.go:125–126 — zone dropped by `netip.PrefixFrom`; netd/publicip/ports.go:72 — `EntryPortOK` checks only the port; saved input `0:100::1%0`
- Already known: no
- What to change: in `EntryPortOK` (deploy-time) and `ParseAllowlist`, refuse an address with `Zone() != ""`; drop the FZ-10 gate and the zone-dropping branch from FuzzAllowlistEntry
- Done when: a unit test shows `tw deploy` refusing `fe80::1%eth0`; `TW_FUZZ_STRICT=1 go test -run '^FuzzAllowlistEntry$' ./netd/publicip/` passes without the gate
- Suites to run: `make lint test`
- Labels: audit-2026-12, bug, agent-ready

### termsafe.Text: the fast path must check the bytes it returns (FZ-11)
- Workstream: fuzzing
- Severity: Low · Verdict: CONFIRMED · Boundary: B1 (operator terminal, invariant I5)
- Evidence: internal/termsafe/termsafe.go:38–41 — `clean(strings.ReplaceAll(s, "\n", ""), true)` then `return s`; saved input `"\xd0\n\x9f"`; cmd/tw/main.go:304, 306 — error text printed through `Text`
- Already known: no
- What to change: add a `keepLF` parameter to `clean`/`cleanUTF8` (LF allowed, everything else as today) and use it in `Text`'s fast path; add `"\xd0\n\x9b"` to `TestText`; drop the FZ-11 gate in `checkClean`
- Done when: `TW_FUZZ_STRICT=1 go test -run '^FuzzString$' ./internal/termsafe/` passes without the gate; `security/attacks` termsafe tests pass
- Suites to run: `make lint test`
- Labels: audit-2026-12, security, agent-ready

### termsafe.String: cleanUTF8 must honour keepTab (FZ-12)
- Workstream: fuzzing
- Severity: Low · Verdict: CONFIRMED · Boundary: B1 (operator terminal, invariant I5)
- Evidence: internal/termsafe/termsafe.go:93–112 — `clean` defers to `cleanUTF8`, which has no `keepTab` and treats TAB as clean (line 109); saved input `"ª\t"`
- Already known: no
- What to change: give `cleanUTF8` the `keepTab` parameter and use it; add `"ª\t"` and `"é\tx"` to `TestString`; drop the FZ-12 gate (the raw-TAB branch and the CheckName branch) in internal/termsafe/fuzz_termsafe_test.go
- Done when: `TW_FUZZ_STRICT=1 go test -run '^FuzzString$' ./internal/termsafe/` passes without the gate
- Suites to run: `make lint test`
- Labels: audit-2026-12, security, agent-ready

### Add `make fuzz`, `scripts/fuzz.sh` and a nightly fuzz job
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: all
- Evidence: Makefile — no fuzz target; .github/workflows/nightly.yml:267 — `v8-check` is the model (own job, `issues: write`, one issue as the signal); 31 `Fuzz*` targets exist today (`git grep -l '^func Fuzz'`)
- Already known: no
- What to change: as in §2.4–2.5 of security/audit-2026-12/fuzzing.md: `scripts/fuzz.sh` (list targets with `go test -list '^Fuzz'`, shard, run each with `-run '^$' -fuzz -fuzztime=$FUZZ_TIME -fuzzminimizetime=10s -parallel 4`, set `TW_FUZZ_STRICT=1`, collect `testdata/fuzz` outputs into `fuzz-artifacts/`, exit non-zero at the end), `.PHONY: fuzz` target, `scripts/fuzz-issue.sh` modelled on scripts/v8-check.sh, nightly job with three shards, corpus cache and artifact upload; document in docs/testing.md
- Done when: `make fuzz FUZZ_TIME=5s` runs every target locally and exits 0; `FUZZ_SHARDS=3 FUZZ_SHARD=1` runs a third of them; a deliberately failing harness produces the artifact and the issue in a workflow_dispatch run
- Suites to run: `make lint test`; `gh workflow run nightly.yml`
- Labels: audit-2026-12, enhancement, agent-ready

### Decide on ClusterFuzzLite
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: all
- Evidence: security/audit-2026-12/fuzzing.md §2.6
- Already known: no
- What to change: nothing until decided; if adopted, add `.clusterfuzzlite/{Dockerfile,build.sh,project.yaml}` building each target with `compile_native_go_fuzzer`, a PR job (code-change fuzzing, 10 min) and a weekly batch job
- Done when: the decision is recorded in docs/testing.md; if adopted, the PR job runs on a test PR
- Suites to run: n/a
- Labels: audit-2026-12, enhancement, needs-decision
- Decision needed: adopt now (PR-time fuzzing of changed code, corpus and crash management; cost: Docker build per run, one more pinned base image, 31 binaries) or defer until the native nightly job exists and the target count passes ~50 (zero new trust, no PR-time fuzzing). Recommendation: defer; land the nightly job first. Meanwhile the native job is the plan.

### Add `scripts/fuzz-cover.sh` to measure corpus coverage per target
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: all
- Evidence: security/audit-2026-12/fuzzing.md §2.8; `go test -run` replays seeds only, not `$(go env GOCACHE)/fuzz`
- Already known: no
- What to change: a script that copies the cached corpus for one target into a temporary `testdata/fuzz/<Fuzz>/`, runs `go test -run "^<Fuzz>$" -coverprofile`, prints per-function coverage for the package and removes the copy; a `make fuzz-cover FUZZ=<name>` wrapper
- Done when: `make fuzz-cover FUZZ=FuzzCanonicalPath` prints `CanonicalPath` coverage after a 60 s campaign
- Suites to run: `make lint`
- Labels: audit-2026-12, enhancement, agent-ready

### Fuzz harness: kvwire entries written by tenant code
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: B1/B2
- Evidence: internal/kvwire/kvwire.go:73 `Decode`, :129 `Fold`, :154 `Page`, :93 `CheckKey`, :108 `CheckMetadata` — binary header + JSON from bucket objects; 2 test files, no fuzz
- Already known: no
- What to change: `internal/kvwire/fuzz_kvwire_test.go`: `FuzzDecode(b []byte)` never panics, `Decode(Encode(h, v))` round-trips for valid headers, a decoded entry's key passes `CheckKey`; `FuzzFoldPage(entries, prefix, cursor, limit)` never panics, page items are sorted, each under `prefix`, `next` cursor resumes without overlap or gap; seeds from the existing tests
- Done when: `go vet` and seed run pass; 60 s campaign with no finding, or findings written up
- Suites to run: `make lint test`
- Labels: audit-2026-12, enhancement, agent-ready

### Fuzz harness: guest ↔ host framing and the VM agent's control channel
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: B1
- Evidence: guest/proto/proto.go:366 `ReadFrame` (1 MiB bound), :221 `MaxFrame`, JSON `Msg` lines; hostd/vm/agent.go:141 `route` (4 MiB scanner, `tokenEqual`); hostd/vm/container.go:253 `demux`
- Already known: no
- What to change: `guest/proto/fuzz_frames_test.go`: `FuzzReadFrame` never panics, refuses `len > MaxFrame`, `ReadFrame(WriteFrame(k, p))` round-trips; `FuzzMsg` decodes any line without panic and rejects unknown kinds; `hostd/vm/fuzz_agent_test.go` (internal): feed `route` a `net.Pipe` with fuzzed bytes, assert it never panics, never acts without the token, and bounds memory; seeds from agent_test.go
- Done when: seed runs pass; 60 s campaigns clean or written up
- Suites to run: `make lint test`; `make e2e-vm` if KVM is available
- Labels: audit-2026-12, enhancement, agent-ready

### Fuzz harness: OCI manifests and references (no tests today)
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: tenant-chosen registries → hostd
- Evidence: internal/oci/oci.go:88 `ParseManifest`, :161 `ValidDigest`, :187 `NewVerifier`, `ParseRef`; the package has no `_test.go`
- Already known: no
- What to change: `internal/oci/fuzz_oci_test.go`: `FuzzParseManifest(b, mediaType)` never panics, honours `MaxManifest`, every returned layer has a valid digest and non-negative size; `FuzzParseRef(s)` round-trips through `Normalize`; `FuzzVerifier(data, digest, size)` accepts iff sha256 and length match; plus a small table test so the package has unit tests at all
- Done when: seed runs pass; 60 s campaigns clean or written up
- Suites to run: `make lint test`; `make e2e-compat` (containers)
- Labels: audit-2026-12, enhancement, agent-ready

### Fuzz harness: node certificates
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: B3/B4
- Evidence: internal/nodecert/nodecert.go:63 `Verify`, :93 `Decode`; wire `<b64url payload>.<b64url sig>`, 24 h TTL, 300 s skew; 1 test file
- Already known: no
- What to change: `internal/nodecert/fuzz_nodecert_test.go`: `FuzzVerifyMutated(idx, x, skew)` — a signed cert verifies within its window and any byte change, other key, other stable node ID or clock outside the window is refused; `FuzzDecode` never panics
- Done when: seed run passes; 60 s campaign clean or written up
- Suites to run: `make lint test`
- Labels: audit-2026-12, enhancement, agent-ready

### Fuzz harness: tw-vmhelper request validation (invariant I8)
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: hostd → root helper
- Evidence: hostd/vm/helperapi/api.go:402 `ReadRequest`, :362 `ParseRights`; the helper's `StartRequest`/`Volume` field checks in hostd/vm/helper; existing `FuzzRegionTable`
- Already known: partially: `FuzzRegionTable` covers one table
- What to change: `hostd/vm/helper/fuzz_validate_test.go`: fuzz the helper's validation of `StartRequest` (paths must be under the allowed roots, no `..`, sizes bounded, fd counts match) with typed arguments; oracle: every accepted request's paths resolve inside the root and every refused one changes nothing; `FuzzParseRights(oob)` never panics and sets CloseOnExec
- Done when: seed run passes on a Linux VM (Lima twd-dev) and the campaign is clean or written up
- Suites to run: `make lint test`; `make e2e-vm` if available
- Labels: audit-2026-12, enhancement, agent-ready

### Fuzz harness: workerd config quoting (differential against a capnp text tokenizer)
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: B1
- Evidence: hostd/gen (config built as text); hostd/gen/capnp_quote_test.go:17 pins quoting for known cases
- Already known: partially: `TestCapnpConfigNotInjectable`
- What to change: `hostd/gen/fuzz_capnp_test.go`: a 60-line tokenizer for capnp text literals in the test; fuzz class, name and binding strings; oracle: the generated config tokenizes to exactly the expected structure (one string literal per field, no new fields) for every input
- Done when: seed run passes; 60 s campaign clean or written up
- Suites to run: `make lint test`; `make e2e-compat`
- Labels: audit-2026-12, enhancement, agent-ready

### Fuzz harness: mgmt's bundle readers
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: B6/B7 (tenant → mgmt)
- Evidence: mgmt/bundle.go:136 `ParseTwConfig`, :158 `BundleStateful`, :227 `BundleCrons`, :259 `bundleFiles`, :304 `BundleContainers`, :334 `BundleConfig`
- Already known: partially: `hostd/bundle` FuzzUnpack/FuzzParse cover the shared tar and config parsers
- What to change: `mgmt/fuzz_bundle_test.go`: build a bundle with `bundle.Pack` from fuzzed file contents, assert each reader never panics, agrees with `hostd/bundle.Parse` on classes and crons, and that a bundle `Parse` refuses is refused by every reader
- Done when: seed run passes; 60 s campaign clean or written up
- Suites to run: `make lint test`; `make test-pg`
- Labels: audit-2026-12, enhancement, agent-ready

### Fuzz harness: telemetry ingestion and trace parsing
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: B1
- Evidence: hostd/telemetry.go:505 `/v1/tail` decode (4 MiB); internal/obs/trace.go:46 `ParseTraceparent`; internal/obs/record.go:205 `ParseFilter`
- Already known: no
- What to change: `internal/obs/fuzz_trace_test.go`: `ParseTraceparent` accepts exactly the W3C grammar (differential against a regexp) and `ParseFilter` never panics; `hostd/fuzz_tail_test.go`: fuzz the tail body through the handler with `httptest` is not `testing.F`-friendly, so fuzz the slimming/decoding function directly: never panics, bounded output, termsafe-clean rendering
- Done when: seed runs pass; 60 s campaigns clean or written up
- Suites to run: `make lint test`; `make e2e-observability`
- Labels: audit-2026-12, enhancement, agent-ready

### Fuzz harness: TLS ClientHello sniffing in sbxnet
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: B1
- Evidence: netd/sbxnet/sbxnet.go:762 `sniff` (crypto/tls ClientHello parse, replayed bytes)
- Already known: no
- What to change: `netd/sbxnet/fuzz_sniff_test.go` (internal): feed `sniff` a `net.Pipe` with fuzzed bytes; oracle: never panics, every byte read is returned for replay, the SNI returned is a valid host name or empty; seeds: a real ClientHello, a truncated one, HTTP bytes
- Done when: seed run passes; 60 s campaign clean or written up
- Suites to run: `make lint test`
- Labels: audit-2026-12, enhancement, agent-ready

### Fuzz harness: r2wire object references
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: B1
- Evidence: internal/r2wire (refs, order and window logic; 2 test files with fixtures)
- Already known: no
- What to change: `internal/r2wire/fuzz_refs_test.go`: decode never panics; encode∘decode identity; `Newer` is a strict total order on valid refs (antisymmetric, transitive on fuzzed triples)
- Done when: seed run passes; 60 s campaign clean or written up
- Suites to run: `make lint test`
- Labels: audit-2026-12, enhancement, agent-ready

### Fuzz harness: tenant wrangler config readers (queuecfg, svcbind, compatflags)
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: B4
- Evidence: internal/queuecfg/queuecfg.go:176 `Parse`, :195 `FromWrangler`; internal/svcbind/svcbind.go:42 `FromWrangler`; internal/compatflags/compatflags.go:119 `InBundle`
- Already known: no
- What to change: one harness per package, `fuzz_wrangler_test.go`: never panics on any JSONC; every accepted config passes its own `Validate`; `ValidName`/`ValidEntrypoint`/`ValidMethod` agree with the regexp the docs state; `InBundle` returns only flags that appear in the input
- Done when: seed runs pass; 60 s campaigns clean or written up
- Suites to run: `make lint test`; `make e2e-queues`; `make e2e-wrangler`
- Labels: audit-2026-12, enhancement, agent-ready

### Fuzz harness: auditfmt.Describe on arbitrary detail maps
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: B4 → B6
- Evidence: internal/auditfmt/auditfmt.go:14 `Describe(kind, objectID, actingFor, code, detail map[string]any, name func)`
- Already known: no
- What to change: `internal/auditfmt/fuzz_describe_test.go`: build the map from fuzzed JSON; oracle: never panics (type assertions on tenant-shaped detail), output is one line and termsafe-clean, `Plumbing(kind)` is stable
- Done when: seed run passes; 60 s campaign clean or written up
- Suites to run: `make lint test`
- Labels: audit-2026-12, enhancement, agent-ready

### Differential fuzz of mgmt's /v1 and /mcp handlers against the OpenAPI document
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: B6/B7
- Evidence: mgmt/api/v1/validate.go — kin-openapi middleware is test-only; mgmt/server.go:189 `readJSON`; mgmt/mcp.go:229 `rpcRequest`
- Already known: partially: the validator exists for tests
- What to change: `mgmt/fuzz_openapi_test.go` using the mgmt `testEnv`: for each POST/PUT route, fuzz the body (typed fields, `go-fuzz-headers` may be justified here); oracle: a request the handler answers 2xx must pass the kin-openapi request validator, and a response must pass the response validator; this is a property test over `httptest`, so use `-parallel 1` and a small corpus
- Done when: seeds pass; one campaign per route group; discrepancies filed
- Suites to run: `make lint test`; `make test-pg`
- Labels: audit-2026-12, enhancement, agent-ready

### Property tests for netd's public ingress: upgrade, hop-by-hop and WebSocket paths
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: B8
- Evidence: netd/public_serve.go:560 `isUpgrade`, :654; netd/public_conns.go; netd/upstream_early.go
- Already known: no
- What to change: `netd/public_props_test.go` with `httptest` and `testing/quick`-style generation (not `testing.F`, which cannot drive sockets): random header sets through the ingress; oracle: hop-by-hop headers never reach the upstream, `Connection` tokens are honoured consistently with `isUpgrade`, identity headers are stripped on every path including the WebSocket upgrade path
- Done when: the property test runs in `make test` under 5 s
- Suites to run: `make lint test`; `make e2e-public` if available
- Labels: audit-2026-12, enhancement, agent-ready

### JS property tests for the asset router and a Go ↔ JS pattern differential
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: B4/B8
- Evidence: hostd/gen/js/assets.js:124–171 (`REDIRECTS`, `fill`, `matchRedirect`, `applyHeaders`, `redirect`); hostd/bundle/assetrules.go:52 `compilePattern` emits `(?<name>`
- Already known: no
- What to change: add `fast-check` as a dev dependency of the `hostd/gen/js` tests (`node --test`); properties: `fill` never throws and only substitutes captured names; a redirect never produces a `Location` with CR/LF; a Go test writes N fuzzed patterns and paths to a JSON fixture and a Node test asserts `new RegExp(re).test(path)` equals Go's `regexp.MustCompile(re).MatchString(path)` for each
- Done when: `make test-js` runs both; the fixture round trip passes for 1,000 cases
- Suites to run: `make lint test`; `make templates-typecheck test-sdk`
- Labels: audit-2026-12, enhancement, agent-ready

### Fuzz harness: the long tail (d1mig.Split, KernelArch)
- Workstream: fuzzing
- Severity: n/a · Verdict: n/a · Boundary: tenant SQL (CLI), operator kernel
- Evidence: internal/d1mig/d1mig.go:214 `Split` (trigger BEGIN/END nesting); hostd/vm/arch.go:34 `KernelArch` (ELF header)
- Already known: no
- What to change: `internal/d1mig/fuzz_split_test.go`: never panics; concatenating the statements with `;` reproduces the input modulo whitespace and comments; `hostd/vm/fuzz_arch_test.go`: never panics on any file, returns only known architectures
- Done when: seed runs pass; 60 s campaigns clean or written up
- Suites to run: `make lint test`
- Labels: audit-2026-12, enhancement, agent-ready
