# fix-telemetry-bounds-1010

Issue #1010: a tail record's event, entrypoint, outcome, method, class,
name and DO ID (and each log line's level) were not bounded, and event,
outcome and class became metrics label values.

## Change

- `internal/obs/record.go`: `Record.Bound` cuts Event, Entrypoint, Outcome,
  Method, Class, Name and DurableObjectID at `MaxFieldBytes` (256) and each
  log line's Level at `MaxLevelBytes` (32), with `cut` (UTF-8 safe).
- `hostd/telemetry.go` (`tail`): bounds the record before the
  `invocations` metric and feeds the labels from the bounded record, so a
  label value is never longer than 256 bytes. The bound runs after the
  object lookup, so lookup by the full name is unchanged.
- `internal/obs/record_bound_test.go`: `TestRecordBoundFields` shows the cut.

## Not done here

`FuzzTailBody` (hostd/fuzz_tail_test.go) and `FuzzRecordRender` are on
branch `fuzz-host-channels` (#944), which has not been pushed or merged,
so the `maxTailField` gate can't be dropped on this branch. A comment on
#944 asks for it to be dropped there, now that the record is bounded.

## Tests

- `go test -run 'TestRecordBoundFields|TestRecordFilterTextBound' ./internal/obs/`: ok
- `go test -run 'Telemetry|Tail|Span|Entry|Metric' ./hostd/`: ok
- `GOOS=linux go vet ./hostd/ ./internal/obs/`: ok
- `make changes-check`: ok (no upgrade-relevant paths changed)
- `make lint test` (after merging origin/master): could not complete. The
  machine's disk was full (under 200 MiB free, shared with other
  worktrees): staticcheck and the linker failed with "no space left on
  device". Relying on CI.
- `make e2e-observability`: failed to build for the same reason (strip:
  no space left on device). Not run to completion.
- `TW_FUZZ_STRICT=1 go test -run '^FuzzTailBody$' ./hostd/` and
  `FuzzRecordRender`: not run, the harnesses aren't on master (see above).
