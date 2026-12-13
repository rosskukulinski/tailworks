Last update: 2026-12-12 20:33 PT. Harnesses for #941 (workerd config quoting) and #945 (TLS ClientHello sniffing) added; one finding fixed in `sniff`; all campaigns clean; PR open.

# fuzz-parsers: fuzz harnesses for workerd config quoting and TLS sniffing

Branch `fuzz-parsers`, from the December 2026 audit's fuzzing workstream
(`security/audit-2026-12/fuzzing.md` §5, tracking #855): issues #941 and
#945. Conventions as the first wave: one `fuzz_<topic>_test.go` per
package, seeds inline, oracles stated in the doc comments, nothing under
`testdata/fuzz/` because no campaign found a crasher.

## What's built

| Target | Package | Oracle |
| --- | --- | --- |
| `FuzzCapnpQuote` | `hostd/gen` (internal) | `cq(s)` is one complete capnp string literal under the grammar of `kj::parse::doubleQuotedString` (what capnp's lexer, and so workerd's config loader, uses for string literals), with no raw control byte, and an independent tokenizer written in the test from that grammar decodes it back to exactly `s`. |
| `FuzzGenerateConfig` | `hostd/gen` (internal) | with tenant-chosen var name and value, class, binding and module path, `config.capnp` tokenizes to exactly the token skeleton of a baseline built from safe names (no field appears or vanishes), each string literal is the baseline's with the tenant strings substituted (one literal per field), every `embed` names a file Generate wrote, and only identifiers pass the validators. |
| `TestCapnpQuoteWorkerd` | `hostd/gen` (external, plain test) | the pinned workerd (1.20261208.1) reads back every `CapnpQuoteSeeds` value from var bindings, so the tokenizer is known to agree with the real parser. Skips without workerd (`TW_WORKERD` or `node_modules/.bin/workerd`). |
| `FuzzSniff` | `netd/sbxnet` (internal) | any bytes over a `net.Pipe`, split at any point: `sniff` never panics; on failure it returns no name and no replay; on success the input starts with a handshake record, the replay equals exactly the bytes it read (counted under it), the whole hello was read, and the name is the `server_name` an independent parser of the record and handshake layout (RFC 5246 §6.2.1, §7.4.1.2; RFC 6066 §3) reads, or "" when that is not a host name. |
| `FuzzSniffHello` | `netd/sbxnet` (internal) | a ClientHello built by crypto/tls's own client for any `ServerName`, plus any trailer, is always sniffed with exactly the name the client sent (when a host name), the whole hello read and every byte replayed; the reference parser is held to crypto/tls's documented `hostnameInSNI` behaviour on the way. |
| `TestSniffSNI`, `TestSniffReadsOnlyTheHello` | `netd/sbxnet` | the fix below, and: after a complete hello with nothing after it, `sniff` returns at once with exactly those bytes read (it never waits for bytes a hello does not need). |

## Finding, fixed here (#945)

`sniff` returned the ClientHello's `server_name` as sent. `serveTLS` then
minted the guest a leaf certificate for it (`ca.leaf`, cached up to 1024
names) and matched HTTPS intercepts against it. crypto/tls does not validate
the name, so a guest (a tenant's container, B1) could have a certificate minted
for any ASCII string up to 64 KiB (x509 refuses only non-IA5 bytes), fill the
proxy's leaf cache with 64 KiB names, and have the parent DO delivered an
intercepted "host" that is not one. Low: the guest's own flow under its own
sandbox CA; no boundary crossed. Fix (`netd/sbxnet/sbxnet.go`, `sniff`): a name
that is not a DNS host name (`validHostName` after lowercasing, at most 253
bytes, not a `*.` pattern) counts as no SNI, so the flow proceeds under the
name the guest dialled. `TestSniffSNI` pins both sides (an IPv4 literal is
still kept: `ca.leaf` puts it in the certificate as an address).

What the harness said before the fix (`go test -run 'FuzzSniff|TestSniff' ./netd/sbxnet/`):

```
--- FAIL: TestSniffSNI (0.01s)
    sniff_test.go:41: ServerName "a b": sniff returned "a b", 1566 replay bytes, <nil>; want "" and the 1566-byte hello
    sniff_test.go:41: ServerName "exa\x00mple.com": sniff returned "exa\x00mple.com", 1575 replay bytes, <nil>; want "" and the 1575-byte hello
    sniff_test.go:41: ServerName "*.example.com": sniff returned "*.example.com", 1576 replay bytes, <nil>; want "" and the 1576-byte hello
    sniff_test.go:41: ServerName "münchen.example": sniff returned "münchen.example", 1579 replay bytes, <nil>; want "" and the 1579-byte hello
    sniff_test.go:41: ServerName "a/b.example": sniff returned "a/b.example", 1574 replay bytes, <nil>; want "" and the 1574-byte hello
    sniff_test.go:41: ServerName "a..example": sniff returned "a..example", 1573 replay bytes, <nil>; want "" and the 1573-byte hello
    sniff_test.go:41: ServerName "aaaa…(254 bytes)": sniff returned it, 1817 replay bytes, <nil>; want "" and the 1817-byte hello
    sniff_test.go:54: a server_name with punctuation: "exa\"mple.c)" <nil>, want ""
--- FAIL: FuzzSniff (0.00s)
    --- FAIL: FuzzSniff/seed#10 (0.00s)
        fuzz_sniff_test.go:332: sniff returned "exa mple\x00om", the ClientHello carries server_name ""
--- FAIL: FuzzSniffHello (0.00s)
    --- FAIL: FuzzSniffHello/seed#6 ... sniff returned "a b" for a ClientHello with server_name "a b", want ""
    --- FAIL: FuzzSniffHello/seed#14 ... sniff returned "\"), (name = \"x" for a ClientHello with server_name "\"), (name = \"x", want ""
```

No finding in `hostd/gen`: `cq` escapes `"`, `\`, LF, CR, TAB and every
other C0 byte and DEL (`\xHH`, which the grammar reads as exactly two hex
digits, so a following hex digit cannot merge into it), and passes bytes
≥ 0x80 raw, which the grammar allows; the structure oracle held on every
input Parse and Generate accepted.

## Campaigns (2026-12-12, this machine, shared with other builds; `-parallel 4`)

| Command | Result |
| --- | --- |
| `go test -run '^$' -fuzz '^FuzzCapnpQuote$' -fuzztime 45s -parallel 4 ./hostd/gen/` | PASS, 793,123 execs, 62 interesting, no crasher |
| `go test -run '^$' -fuzz '^FuzzGenerateConfig$' -fuzztime 45s -parallel 4 ./hostd/gen/` | PASS, 244,056 execs, 161 interesting, no crasher |
| `go test -run '^$' -fuzz '^FuzzSniff$' -fuzztime 45s -fuzzminimizetime=0 -parallel 4 ./netd/sbxnet/` | PASS, 1,299,322 execs, 237 interesting, no crasher |
| `go test -run '^$' -fuzz '^FuzzSniffHello$' -fuzztime 45s -fuzzminimizetime=0 -parallel 4 ./netd/sbxnet/` | PASS, 313,109 execs, 261 interesting, no crasher |

Why `-fuzzminimizetime=0` for the sniff targets: a ClientHello is 1.5 KiB and
Go's byte-slice minimizer is quadratic in input length, so with the default
60 s budget every new interesting input parks a worker for the full minute
and the campaign reports 0 execs/s (a first 45 s run managed 1,077 execs; a
20,000-candidate replay of the minimizer's own transformations in-process
found no input slower than 2 s, so nothing hangs). The fuzzing report's §2.4
proposes `-fuzzminimizetime=10s` for every target for the same reason; the
harness comment says so.

## Gates (after merging origin/master at 2b3eecc7)

| Command | Result |
| --- | --- |
| `go test -count=1 ./hostd/gen/... ./netd/sbxnet/...` | ok (hostd/gen 34.5s with the pinned workerd after `npm ci` + `npm run -w @tailworks/tailnet build`, netd/sbxnet 0.3s) |
| `TW_FUZZ_STRICT=1 go test -count=1 -run '^Fuzz' ./hostd/gen/... ./netd/sbxnet/...` | ok (hostd/gen 0.314s, netd/sbxnet 0.107s) |
| `go test -count=1 -run TestCapnpQuoteWorkerd -v ./hostd/gen/` | PASS against workerd 2026-12-08 (the pin), after `npm ci` in the worktree |
| `sh scripts/check-changes.sh` | ok (no upgrade-relevant paths changed; no release-note fragment needed) |
| `make lint` | exit 0 (gofmt, vet incl. all e2e tags, staticcheck, govulncheck, api/compat/changes checks, check-secrets) |

Not run: `make test` (CI runs it on the PR), `make e2e-compat` (#941 lists
it; this branch changes no production code in `hostd/gen`, only tests).

## Gaps and next steps

- The sniff harnesses log, without failing, a ClientHello that the reference
  parser reads but crypto/tls refuses (duplicate or empty names, a trailing
  dot, ECH, cipher-list parity): crypto/tls's stricter validation, not a
  sbxnet gap, and the list cannot be enumerated for a strict assertion.
- `FuzzGenerateConfig` covers vars, classes, bindings and module paths; secrets,
  queue, workflow, store and service names go through the same `cq` (covered by
  `FuzzCapnpQuote`) but not through the structure oracle.
- A nightly `make fuzz` (fuzzing report §2.4, its own issue) should run these
  with `-fuzzminimizetime=10s`.
