Last update: 2026-12-13 09:05 PT. Raw TCP egress to the internet is opt-in per workload (`tailnet.egress.tcp`); a per-workload cap on new internet flows (issue #914).

# fix-egress-policy-914

Issue #914, decision (maintainer, 2026-12-13): option 3. Raw TCP egress to
the internet (stock `connect()`, `node:net`, `ctx.tailnet.connect()`)
becomes opt-in per workload; `fetch()` is unchanged; a per-workload cap
applies to new internet flows; TCP port 25 stays refused; ADR-049 and
ADR-052 get dated amendments.

## What's built

- **`tailworks.jsonc` `tailnet.egress.tcp`** (`hostd/bundle/tcpegress.go`,
  shares `parseEgressSetting` with `tailnet.egress.internet`; schema in
  `schema/tailworks.schema.json`): absent, `false` or `[]` refuse sockets
  to public addresses; `true` allows what `tailnet.egress.internet`
  allows; a list of `host[:port]` entries allows only those, and
  `egress.internet` must allow them too. Feature string `tcp-egress`
  (`internal/features`): a bundle that sets the key is placed only on hosts
  that read it.
- **netd** (`netd/egress_tcp_optin.go`): `DialEgressTCP` marks a socket
  dial; `tcpEgressPolicy` refuses an internet socket without the opt-in
  with `tcp_egress_unavailable` (403), before the port policy (port 25).
- **Flow cap** (`netd/egress_flowcap.go`): a token bucket per workload
  (`InternetPolicy.FlowKey`, all its objects together),
  `DefaultInternetFlowRate` 200/s, bursts of 5x (1000); a new internet
  flow (a `fetch()` connection that isn't reused, a socket) past it is
  refused with `internet_flow_limit` (429) before DNS. A flood is one
  episode: logged at its start and end, one `deny` audit record per episode
  (`hostd/egressdeny.go`, `OnFlowCap`) with the count. Tailnet flows are
  not counted; containers (sbxnet) are not affected. At most 4096 buckets,
  swept every 30 s.
- **hostd** (`hostd/egressdeny.go`): every egress refusal is counted on
  `tw.platform.host.egress_refused` (`tw.tenant.id`, `tw.workload`,
  `tw.error.code`); per-refusal deny records stay, except for
  `internet_flow_limit` (one per episode). A Node app's CONNECT to port 80
  or 443 is HTTP(S) egress (`DialEgress`); any other port is a socket
  (`DialEgressTCP`). The microVM tier's gateway handlers use the same
  `serveConnect`, so the opt-in applies there too.
- **tw-hostd** `-internet-flow-rate` (default 200, `-1` = no cap;
  `hostd.Config.InternetFlowRate`). `tw up` uses the default.
- **SDK**: `js/packages/tailnet/src/errors.ts` knows both codes (status
  and title); `make gen-js` regenerated `hostd/gen/js/tw-rt.js`.
- Hotspot edits are one field or one line each (`hostd/host.go`,
  `hostd/http.go`, `netd/registry.go`).

## Docs and records

`docs/tailworks-jsonc.md` (`#tailnetegresstcp`), `docs/limits.md`
("Requests" row; the "Limits that don't exist" row for it is gone),
`docs/errors.md` (both codes, When and Fix), `docs/security-model.md`
(Egress), `security/THREAT-MODEL.md` (B11, `Revised:` line),
ADR-049 and ADR-052 (status "Amended (2026-12-13, issue #914)" and an
amendment paragraph; index rows), `docs/COMPAT.md`, `docs/wrangler.md`,
`docs/recipes.md`, `docs/node-tier.md`, `docs/upgrading.md`,
`docs/observability.md`, `agent/skills/tw-debug/SKILL.md`,
`security/LEDGER.md` (`H-egress-abuse` row edited in place),
`changes/fix-egress-policy-914.md` (`kind: security`).

Templates and `js/packages`: `grep -rn "connect(\|cloudflare:sockets\|node:net"
templates/ js/packages/` finds no template that opens raw TCP to the
internet (only the SDK runtime, its tests, the node package's `net`
patching and a browser WebSocket `connect()`), so no template config
changed and `tw types` had nothing to do.

## Tests

New: `netd.TestInternetEgressTCPOptIn` (SocketOffByDefault, SocketOptIn,
SocketList, FlowCap), `netd.TestFlowCap*`, `hostd/bundle.TestTCPEgress`,
`internal/features.TestRequiredTCPEgress`, `hostd.TestInternetFlowCap`,
`hostd.TestNodeTCPEgress`; `hostd.TestTCPEgressInternet` rewritten for the
opt-in (OffByDefault, OptIn, OptOut, Allowlist, TCPList, Port25).

Mutation checks (each reverted): `tcpEgressPolicy` disabled fails
`hostd.TestTCPEgressInternet` OffByDefault and TCPList and netd's
SocketOffByDefault and SocketList; `takeInternetFlow` disabled fails
`hostd.TestInternetFlowCap` ("admitted 16 of 16") and netd's FlowCap; a
deny record per refusal fails `TestInternetFlowCap` ("want one deny
record ... got 11"); the Node port split forced either way fails
`TestNodeTCPEgress`.

```
$ go test -count=1 ./netd/... ./hostd/... ./internal/features/ ./internal/hostdrun/ ./docs/
ok  	github.com/rosskukulinski/tailworks/netd	91.788s
ok  	github.com/rosskukulinski/tailworks/netd/nettest	2.393s
ok  	github.com/rosskukulinski/tailworks/netd/publicip	0.129s
ok  	github.com/rosskukulinski/tailworks/netd/sbxnet	0.276s
ok  	github.com/rosskukulinski/tailworks/hostd	228.449s
ok  	github.com/rosskukulinski/tailworks/hostd/bundle	0.273s
ok  	github.com/rosskukulinski/tailworks/hostd/dobucket	0.484s
ok  	github.com/rosskukulinski/tailworks/hostd/fakemgmt	0.379s
ok  	github.com/rosskukulinski/tailworks/hostd/gen	29.301s
?   	github.com/rosskukulinski/tailworks/hostd/hostdtest	[no test files]
ok  	github.com/rosskukulinski/tailworks/hostd/image	1.033s
ok  	github.com/rosskukulinski/tailworks/hostd/mgmtapi	0.153s
?   	github.com/rosskukulinski/tailworks/hostd/mgmtapi/v1	[no test files]
ok  	github.com/rosskukulinski/tailworks/hostd/r2	0.201s
?   	github.com/rosskukulinski/tailworks/hostd/r2/r2test	[no test files]
ok  	github.com/rosskukulinski/tailworks/hostd/sandbox	0.281s
?   	github.com/rosskukulinski/tailworks/hostd/sandbox/sandboxtest	[no test files]
ok  	github.com/rosskukulinski/tailworks/hostd/vm	4.974s
ok  	github.com/rosskukulinski/tailworks/hostd/vm/helper	0.124s
ok  	github.com/rosskukulinski/tailworks/hostd/vm/helperapi	0.279s
ok  	github.com/rosskukulinski/tailworks/hostd/vm/vzapi	0.123s
ok  	github.com/rosskukulinski/tailworks/internal/features	0.267s
ok  	github.com/rosskukulinski/tailworks/internal/hostdrun	2.125s
ok  	github.com/rosskukulinski/tailworks/docs	0.315s

$ go test -count=1 -v -run 'TestTCPEgressInternet|TestInternetFlowCap|TestNodeTCPEgress' ./hostd/
    egressdeny_test.go:85: flood: 5 admitted, 11 refused (internet_flow_limit) in 310.257625ms
--- PASS: TestNodeTCPEgress (1.76s)
--- PASS: TestTCPEgressInternet (6.86s)
    --- PASS: TestTCPEgressInternet/OffByDefault (1.57s)
    --- PASS: TestTCPEgressInternet/OptIn (0.71s)
    --- PASS: TestTCPEgressInternet/OptOut (0.67s)
    --- PASS: TestTCPEgressInternet/Allowlist (0.68s)
    --- PASS: TestTCPEgressInternet/TCPList (0.90s)
    --- PASS: TestTCPEgressInternet/Port25 (1.47s)
--- PASS: TestInternetFlowCap (7.80s)
ok  	github.com/rosskukulinski/tailworks/hostd	8.190s

$ go test -count=1 -v -run 'TestInternetEgressTCPOptIn|TestFlowCap|TestTCPEgress|TestRequiredTCPEgress' ./netd/ ./hostd/bundle/ ./internal/features/
--- PASS: TestFlowCapBucket (0.00s)
--- PASS: TestFlowCapSweep (0.00s)
--- PASS: TestFlowCapTableBounded (0.00s)
--- PASS: TestFlowCapValues (0.00s)
--- PASS: TestInternetEgressTCPOptIn (3.02s)
    --- PASS: TestInternetEgressTCPOptIn/SocketOffByDefault (0.03s)
    --- PASS: TestInternetEgressTCPOptIn/SocketOptIn (0.00s)
    --- PASS: TestInternetEgressTCPOptIn/SocketList (0.02s)
    --- PASS: TestInternetEgressTCPOptIn/FlowCap (2.53s)
ok  	github.com/rosskukulinski/tailworks/netd	3.204s
--- PASS: TestTCPEgress (0.00s)
ok  	github.com/rosskukulinski/tailworks/hostd/bundle	0.248s
--- PASS: TestRequiredTCPEgress (0.00s)
ok  	github.com/rosskukulinski/tailworks/internal/features	0.037s

$ (cd js/packages/tailnet && npm test)
# pass 76, fail 0

$ make cli-docs
docs/cli.md unchanged (the flag is tw-hostd's, not in the generated docs)
```

LINT_PLACEHOLDER

## Findings and gaps

- Containers are not capped and not affected by `egress.tcp`: their
  internet egress is sbxnet's, governed by `egress.internet` and
  `enableInternet`.
- `tw up` can't change the cap (it uses the default); an operator who needs
  another rate runs tw-hostd with `-internet-flow-rate`.
- The cap counts new flows, not bytes or open connections; a workload can
  still hold many long-lived flows (the per-object 256-socket limit
  applies to sockets).
- Stock `connect()` sees a refusal only as "Network connection lost"
  (workerd's socket API has no typed error); the code is in `tw audit` and
  on `tw.platform.host.egress_refused`.
