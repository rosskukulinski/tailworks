Last update: 2026-12-12 21:28 PT. Fixes for the three findings the host-channel fuzz harnesses (#1038) left gated: #1013 (`ParseRights` is total), #1021 (a refused packet leaves no descriptor open, on either side of the helper socket), #1036 (tenant timestamps bounded to a day of the host's clock; `emit` never drops a record silently). The three strict gates are unconditional and their `SKIP` lines left `scripts/fuzz.sh`.

# Fix the host-channel fuzz findings (branch `fix-host-channel-findings`)

Based on #1038 (`fuzz-host-channels`, the harnesses and committed seeds;
its status is `status/fuzz-host-channels.md`), with master merged in.
Issues #1013, #1021, #1036 (audit program #855, fuzzing workstream).

## What changed

### #1013: `helperapi.ParseRights` is total

`hostd/vm/helperapi/api.go`: a control message whose data length is not a
multiple of 4 is skipped before `syscall.ParseUnixRights`, which indexes
its data four bytes at a time and panicked on one (the kernel never writes
such a length, so it was not reachable from the socket). Intact messages
around a malformed one still yield exactly their descriptors.

### #1021: a refused packet leaves no descriptor open

New `hostd/vm/helperapi/recv.go`: `readPacket` is the one place either
side reads the helper socket. It parses the packet's SCM_RIGHTS whatever
`ReadMsgUnix` returned (the kernel installs them before the read returns,
for an empty packet too, which Go reports as `io.EOF` with `n == 0`) and
closes them on any error, so an error owns nothing. An empty packet that
carries descriptors is refused as `bad packet: empty, with N descriptors`
instead of read as the peer hanging up (Go's writers never send one;
`sendmsg(2)` can). `ReadRequest` (helper) and `Conn.read` (hostd) read
through it; accepted packets keep the close-on-exec behaviour. hostd's
`Do` now reports that error (`helper connection closed: bad packet: ...`)
where it reported EOF.

### #1036: tenant timestamps are bounded; `emit` is never silent

New `hostd/telemetry_time.go`: `tenantTimeWindow` (24 h) and `tenantTime`,
which takes a tenant's millisecond timestamp only within the window of the
host's clock and otherwise returns the caller's fallback. `tail` uses the
host's time for the record and the record's time for a log line or
exception (so a `t` that is missing or out of range now carries the
record's time, where it carried the zero time, year 1, before);
`runtimeSpans` uses the zero time and keeps its stricter skip. `msTime` is
gone (its `int64(ms)` was implementation-defined past 2^63). `emit` counts
a record `json.Marshal` refuses in `tw.logs.dropped` and logs it once
(`encodeFailed`); the counter's help text and the `docs/observability.md`
row name the second cause.

### Harnesses, tests, notes

- `FuzzParseRights` calls `ParseRights` directly (a panic fails the run);
  `FuzzReadRequest` fails on a leak; `FuzzTailBody` fails on a record that
  does not marshal and checks every time in a held record is within
  `tenantTimeWindow` of the clock. The `miss` helpers are gone from both
  packages. Seeds unchanged. `scripts/fuzz.sh`: the three `SKIP` lines
  removed.
- Unit tests replaying each seed: `TestParseRightsSkipsMalformedLength`
  (linux, darwin; every data length up to four descriptors, and a
  malformed message followed by an intact one),
  `TestReadRequestRefusesEmptyPacketWithRights` and
  `TestConnReadRefusesEmptyPacketWithRights` (linux; `/proc/self/fd`
  before and after), `TestTailBoundsTenantTime` and
  `TestEmitCountsUnencodableRecord`.
- Release note `changes/fix-host-channel-findings.md` (security,
  `upgrade: []`).

## Commands and results

macOS (Go 1.27.5 darwin/arm64), this worktree:

```
$ go test -count=1 ./hostd/ ./hostd/vm/... ./internal/obs/ 2>&1 | tail -15
ok  	github.com/rosskukulinski/tailworks/hostd	10.843s
ok  	github.com/rosskukulinski/tailworks/hostd/vm	4.786s
ok  	github.com/rosskukulinski/tailworks/hostd/vm/helper	0.044s
ok  	github.com/rosskukulinski/tailworks/hostd/vm/helperapi	0.055s
ok  	github.com/rosskukulinski/tailworks/hostd/vm/vzapi	0.043s
ok  	github.com/rosskukulinski/tailworks/internal/obs	0.114s

$ TW_FUZZ_STRICT=1 go test -count=1 -run '^Fuzz' ./hostd/ ./hostd/vm/helperapi/
ok  	github.com/rosskukulinski/tailworks/hostd	0.377s
ok  	github.com/rosskukulinski/tailworks/hostd/vm/helperapi	0.052s

$ TW_FUZZ_STRICT=1 go test -count=1 -v -run '^FuzzTailBody/time-year-out-of-range$' ./hostd/
--- PASS: FuzzTailBody (0.00s)
$ TW_FUZZ_STRICT=1 go test -count=1 -v -run '^FuzzParseRights/5aaa0f902bfb89f9$' ./hostd/vm/helperapi/
--- PASS: FuzzParseRights (0.00s)
```

Linux (Lima `twd-dev`, Go 1.27.5 linux/arm64, the tree copied with `git archive`):

```
$ go test -count=1 ./hostd/vm/helperapi/ ./hostd/vm/helper/
ok  	github.com/rosskukulinski/tailworks/hostd/vm/helperapi	0.011s
--- FAIL: TestMakeScratchNeverReusesAFile (0.04s)
    scratch_linux_test.go:41: chown /tmp/TestMakeScratchNeverReusesAFile4258209396/001/fresh.ext4: operation not permitted
FAIL	github.com/rosskukulinski/tailworks/hostd/vm/helper	4.096s
$ sudo -n env PATH=... GOCACHE=/tmp/root-gocache go test -count=1 ./hostd/vm/helper/
ok  	github.com/rosskukulinski/tailworks/hostd/vm/helper	2.286s

$ TW_FUZZ_STRICT=1 go test -count=1 -run '^Fuzz' ./hostd/ ./hostd/vm/helperapi/
ok  	github.com/rosskukulinski/tailworks/hostd	0.014s
ok  	github.com/rosskukulinski/tailworks/hostd/vm/helperapi	0.004s

$ TW_FUZZ_STRICT=1 go test -count=1 -v -run '^(TestReadRequestRefusesEmptyPacketWithRights|TestConnReadRefusesEmptyPacketWithRights|TestParseRightsSkipsMalformedLength|FuzzReadRequest/empty-packet-with-rights|FuzzParseRights/5aaa0f902bfb89f9)$' ./hostd/vm/helperapi/
--- PASS: TestReadRequestRefusesEmptyPacketWithRights (0.00s)   (5 subtests)
--- PASS: TestConnReadRefusesEmptyPacketWithRights (0.00s)
--- PASS: TestParseRightsSkipsMalformedLength (0.00s)
ok  	github.com/rosskukulinski/tailworks/hostd/vm/helperapi	0.004s
```

`TestMakeScratchNeverReusesAFile` (not touched here; on master since
2026-11-24) needs to `chown` and fails as the Lima user; the package passes
as root.

Strict campaigns, 20 s each, `-fuzzminimizetime=5s -parallel 2`, no new
corpus file written:

| Target | Where | Executions | New interesting | Result |
| --- | --- | --- | --- | --- |
| `FuzzParseRights` | macOS | 2,010,110 | 1 (total 26) | PASS |
| `FuzzTailBody` | macOS | 41,763 | 14 (total 234) | PASS |
| `FuzzReadRequest` | Lima | 570,154 | 38 (total 547) | PASS |

Lint:

```
$ make lint        # api-check, compat-check, changes-check, gofmt, go vet (all tag sets), staticcheck, check-secrets
... check-secrets-test: ok (11 fixtures)
check-secrets: ok
$ make changes-check
check-changes: ok (no upgrade-relevant paths changed)
```

## Left out

- `make test` in full (shared machine; CI runs it on the PR).
- `make e2e-vm` (needs KVM) and `make e2e-observability`, the suites the
  issues name; not run here.
- Nothing posted to the issues beyond the existing claim comments.
