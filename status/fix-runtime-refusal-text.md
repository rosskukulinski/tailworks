Last update: 2026-12-13 PT. The runtime's text in cron, queue and store-admin errors is redacted, escaped and clipped.

# The runtime's text in hostd's errors (#1107 follow-up)

PR #1112 (#1107) bounded what hostd reads from the runtime, and escaped
the kill's and the approval delivery's quotes of it. Its agent found three
more errors that quote the runtime with only `netd.Redact`:

- `cron.go`: a refused cron run quoted up to 64 KiB of the answer.
- `queues.go`: a refused queue batch quoted up to 1 MiB.
- `storeadmin.go`: `store_unavailable` carried net/http's whole error,
  which can quote a malformed answer from the runtime.

They now go through `runtimeText` (new `hostd/runtimetext.go`): redacted,
non-printing runes replaced (`printable`, as for the approval delivery),
and clipped to 512 runes. The cron run's and queue batch's own `Error`
fields (the tenant's error, shown to the tenant) are unchanged.

## Tests

- `go test -count=1 -run TestRuntimeRefusalText ./hostd/`: ok.
  `TestRuntimeRefusalText` quotes a body with ANSI escapes, CR/LF, a bidi
  override and 4 KiB of filler, and checks the result is printable and
  clipped.
- `make lint`: exit 0 (after escaping U+202E in the test's literal:
  staticcheck ST1018).
- `make test`: exit 0 (started at load 14).
- `make changes-check`: ok (no upgrade-relevant paths).
