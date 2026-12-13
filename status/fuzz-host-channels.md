Last update: 2026-12-12 20:56 PT. Second-wave fuzz harnesses for the guest ⇄ host channels, tw-vmhelper's request validation and telemetry ingestion (issues #937, #940, #944); six findings filed (#1009, #1010, #1011, #1013, #1021, #1036). Three were fixed on master while this branch was open (#1009 by #1016, #1010 by #1015, #1011 by #1018), so their harnesses now assert the fixes; #1013, #1021 and #1036 stay gated behind `TW_FUZZ_STRICT=1` with a committed seed.

# Fuzz harnesses: host channels (branch `fuzz-host-channels`)

From the December 2026 audit's fuzzing workstream
(`security/audit-2026-12/fuzzing.md`, tracking #855). Test files only; no
production code changed. Each harness states its oracle in its file
comment, and an oracle miss on a known finding is logged by default and
fatal under `TW_FUZZ_STRICT=1` (the audit's convention; `scripts/fuzz.sh`
skips those targets in the nightly strict run, one line per finding).

## Targets

| Package | Target | Oracle |
| --- | --- | --- |
| `guest/proto` | `FuzzReadFrame` | returns exactly the frame the header declares and consumes nothing past it; refuses `len > MaxFrame` on the header alone (no payload read, no allocation) |
| `guest/proto` | `FuzzFrameRoundTrip` | `ReadFrame(WriteFrame(k, p))` is `(k, p)`; two frames back to back are read apart intact; a payload over `MaxFrame` is refused by the reader |
| `guest/proto` | `FuzzMsg` | any line decodes without panic; a `Msg` re-encodes to one line (the channel is newline-delimited) and that line is a fixed point; `HelloProto() >= 1` |
| `hostd/vm` | `FuzzRoute` | a connection becomes the control channel, records events or reaches an exec only with the token that names it; with the token, the events held are exactly the decodable non-resp, non-log lines in order (at most 256), a resp answers its pending op once, the exec gets exactly the bytes after the first line, and the guest's stage times are kept within #990's bounds |
| `hostd/vm` | `FuzzExecDemux` | stdout/stderr bytes reach their pipe in order; an unknown frame kind is skipped by its declared length; the first exit frame ends the exec with its int32 code; a malformed frame ends it with an error and `-1` |
| `hostd/vm/helperapi` | `FuzzRequestDecode` | any packet decodes without panic; encode∘decode is a fixed point; `Volume.String` does not depend on the key |
| `hostd/vm/helperapi` | `FuzzCompatible` | `Check` and `Compatible` agree; a peer speaking our `Version` is accepted, a well-formed range outside `[MinVersion, Version]` is not |
| `hostd/vm/helperapi` | `FuzzParseRights` | never panics (gated, #1013); an intact message yields exactly its descriptors; every descriptor handed back is close-on-exec |
| `hostd/vm/helperapi` | `FuzzReadRequest` (Linux) | on a SEQPACKET pair fed with raw `sendmsg(2)`: a refused packet leaks no descriptor (gated for the empty packet, #1021); an accepted one hands back exactly the descriptors sent, all close-on-exec |
| `hostd/vm/helper` | `FuzzStartRequestValidation` (Linux) | `Server.start` on a slot-less server accepts exactly what an independent statement of the I8 field constraints accepts (`wantStart`, Volume fields included since #1016), refuses with `bad_request`, stops at `capacity`, closes every descriptor |
| `hostd/vm/helper` | `FuzzVolumeAttachValidation` (Linux) | `volumes.attach` refuses a bad key or name with `bad_request` before looking at the image, stops with `volume_invalid` on a non-image before any lock, loop device or cryptsetup; the fence table is unchanged |
| `internal/obs` | `FuzzParseTraceparent` | accepts exactly the W3C grammar (differential against a regexp model: version `ff` and all-zero IDs refused, version `00` exactly 55 bytes); round-trips through `String` |
| `internal/obs` | `FuzzParseFilter` | refuses exactly a bad status or a value over 256 bytes; what it accepts round-trips through `Values`; `Match` never panics |
| `internal/obs` | `FuzzRecordRender` | after `Bound` the record is within the documented limits; `Text` is a fixed point of `termsafe.Text`; the JSON line is one line |
| `hostd` | `FuzzTailBody` | the `/v1/tail` body decoded as `hostAPI` decodes it, through `tail` and `runtimeSpans`: no panic, join tables within `maxPending`, every held record bounded (short tenant strings to `obs.MaxFieldBytes` since #1015) and terminal-safe after `Bound`, metrics exposition valid and one series per distinct (bounded) label set (injective key since #1018); gated: a timestamp past the year 9999 makes the record unmarshalable (#1036) |

Not filed: a `FrameExit` whose payload is not 4 bytes ends the exec with
code 0 (`fcExec.demux`); the guest controls its own exec's exit code either
way, so no boundary is crossed (noted in `FuzzExecDemux`'s comment).
`FuzzMsg` covers "rejects unknown kinds" at the agent level: `FuzzRoute`
refuses any first line that is not a `hello` or `stream`, and
`FuzzExecDemux` skips unknown frame kinds.

## Findings (committed seeds; the harness logs the open ones, strict mode fails)

| Issue | Severity | What | Seed |
| --- | --- | --- | --- |
| #1009 | Low | tw-vmhelper validated `Volume.Key`/`Name` only in `volumes.attach`, after the netns, chroot and vsock listener existed. Fixed by #1016 (`checkVolume` runs in `start`); the harness asserts it, no gate | `hostd/vm/helper/testdata/fuzz/FuzzStartRequestValidation/volume-short-key`, `volume-empty-name` |
| #1010 | Medium | a tail record's event, entrypoint, outcome, method, class, name, DO id and log levels were bounded only by the 4 MiB body; they become metrics label values (up to 2000 series × 4 MiB). Fixed by #1015 (`Bound` cuts them to `obs.MaxFieldBytes`, before the labels); the harness asserts it, no gate | `hostd/testdata/fuzz/FuzzTailBody/unbounded-outcome` |
| #1011 | Low | `obs` keyed a series by `strings.Join(labels, "\x00")`: label values with NUL collided (within the tenant's own series). Fixed by #1018 (length-prefixed `seriesKey`); the harness asserts it, no gate | `hostd/testdata/fuzz/FuzzTailBody/nul-label-collision` |
| #1013 | Info | `helperapi.ParseRights` panics via `syscall.ParseUnixRights` on a cmsg data length not a multiple of 4; the kernel never writes one, so not reachable from the socket | `hostd/vm/helperapi/testdata/fuzz/FuzzParseRights/5aaa0f902bfb89f9` (fuzzer-found) |
| #1021 | Low | `helperapi.ReadRequest` returns on EOF/error before `ParseRights`, so an empty packet with rights (sendable with raw `sendmsg(2)`, not with Go's writers) leaks its descriptors into the root helper | `hostd/vm/helperapi/testdata/fuzz/FuzzReadRequest/empty-packet-with-rights` |
| #1036 | Low | a tail event's `time` (or a log line's or exception's `t`) past the year 9999 gives a record whose `time.Time` refuses to marshal; `emit` drops it silently (no `logsDropped`, no log) while the metrics count it | `hostd/testdata/fuzz/FuzzTailBody/time-year-out-of-range` (fuzzer-found, 10 s into the campaign on the merged tree) |

## Commands and results

Seed runs (macOS, Go 1.27.5), merged tree:

```
go test -count=1 ./guest/proto/... ./hostd/vm/... ./hostd/ ./internal/obs/ -run '^Fuzz'
ok  guest/proto  ok  hostd/vm  ok  hostd/vm/helper  ok  hostd/vm/helperapi  ok  hostd  ok  internal/obs
```

Strict run: passes except on the committed seeds of the open findings:

```
TW_FUZZ_STRICT=1 go test -count=1 ./guest/proto/... ./hostd/vm/... ./hostd/ ./internal/obs/ -run '^Fuzz'
FAIL hostd/vm/helperapi  FuzzParseRights/5aaa0f902bfb89f9 (#1013)
FAIL hostd               FuzzTailBody/time-year-out-of-range (#1036; the #1010 and #1011 seeds pass since #1015 and #1018)
ok   guest/proto, hostd/vm, hostd/vm/helper, internal/obs
```

Campaigns, `go test -run '^$' -fuzz '^<Name>$' -fuzztime 45s -fuzzminimizetime 10s -parallel 4 ./<pkg>/`
(the first eight ran with the default 60 s minimization budget, which is
why `FuzzRoute` shows few executions: its workers spent the time
minimizing its 50 new inputs):

| Target | Executions | New inputs | Result |
| --- | --- | --- | --- |
| `FuzzReadFrame` | 8,058,387 | 0 (10) | clean |
| `FuzzFrameRoundTrip` | 1,643,813 | 3 (7) | clean |
| `FuzzMsg` | 8,406,489 | 474 (496) | clean |
| `FuzzRoute` | 99,572 (60 s minimization budget); rerun with 10 s: 865,989; on the merged tree with #990's bounds in the oracle: 275,886 | 50 (67); 251 (394); 38 (432) | clean |
| `FuzzExecDemux` | 1,145,646 | 18 (26) | clean |
| `FuzzRequestDecode` | 9,504,631 | 469 (484) | clean |
| `FuzzCompatible` | 9,938,187 | 3 (11) | clean |
| `FuzzParseRights` | crashed at once (#1013, now gated); rerun: 5,453,137 | 14 (25) | finding, then clean (gated miss logged) |
| `FuzzParseTraceparent` | 1,310,444 | 101 (119) | clean |
| `FuzzParseFilter` | 1,855,235 | 131 (140) | clean |
| `FuzzRecordRender` | 209,455 | 204 (209) | clean |
| `FuzzTailBody` | 317,546 (before #1015/#1018, gated misses logged); on the merged tree: crashed after 10 s with #1036, then gated and rerun: 90,538 (lint ran alongside) | 153 (170); 38 (220) | finding, then clean (gated miss logged) |

Linux-only harnesses, in the Lima VM `twd-dev` (Linux arm64, Go 1.27.5,
`GOTOOLCHAIN=local`), same tree synced with `tar | limactl shell`:

```
go test -count=1 ./hostd/vm/helper/ ./hostd/vm/helperapi/ -run '^Fuzz'
ok  hostd/vm/helper 0.009s   ok  hostd/vm/helperapi 0.012s
TW_FUZZ_STRICT=1 go test -count=1 ./hostd/vm/helper/ ./hostd/vm/helperapi/ -run '^Fuzz'
ok   hostd/vm/helper (the #1009 seeds pass since #1016)
FAIL hostd/vm/helperapi  FuzzReadRequest/empty-packet-with-rights (#1021), FuzzParseRights/5aaa0f902bfb89f9 (#1013)
```

| Target (Linux) | Executions | New inputs | Result |
| --- | --- | --- | --- |
| `FuzzStartRequestValidation` | 884,780 (before #1016, gated misses logged); rerun on the merged tree: 1,604,846 | 146 (160); 43 (203) | clean |
| `FuzzVolumeAttachValidation` | 1,761,672 | 21 (28) | clean |
| `FuzzReadRequest` | 494,525 | 502 (509) | clean (gated miss logged) |

No campaign wrote a new crasher; the committed seeds are the ones named in
the findings table.

Also run: `GOOS=linux GOARCH=arm64 go vet ./hostd/vm/... ./guest/...` (ok);
`make changes-check` (ok: no upgrade-relevant paths changed, so no release
note); `make lint` once at the end (passes on the final tree: gofmt, vet, staticcheck, govulncheck, the tagged vets, check-secrets ok). The full `make test`
runs in CI only (other branches were building on this machine).

## Notes for whoever fixes the findings

- `scripts/fuzz.sh` skips `FuzzTailBody`, `FuzzParseRights` and
  `FuzzReadRequest` in the nightly strict run; each skip line names its
  issue and goes with the fix, together with the `miss(...)` gate in the
  harness. (#1009, #1010 and #1011 went that way already: their fixes
  landed while this branch was open, so the gates became plain assertions
  and the skip lines were dropped.)
- `FuzzRoute`'s stage-time oracle uses the bounds #990 added
  (`maxGuestStages`, `maxGuestStageKey` in `hostd/vm/agentbounds.go`,
  issue #894): no key over `maxGuestStageKey` is kept, and of the keys
  within that bound every one up to `maxGuestStages` is. #990 landed while
  this branch was open; its `maxGuestHandshakes` cap does not affect the
  harness (one connection per iteration on a fresh agent).
- `FuzzTailBody` inspects the records the join tables hold (a traceparent
  or an entry key keeps a record pending); records that `emit` writes at
  once are covered by `FuzzRecordRender` for the rendering half.
