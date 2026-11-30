Last update: 2026-11-29 PT. TestKeepEarlyAnswerNoAnswer prints a phase timeline when a POST is slow (part of #429).

# netd-early-trace-429

#429: `netd:TestKeepEarlyAnswerNoAnswer` once took 12 s for one POST in CI
(and again, 12.03 s, under a full local `make test`). The cause isn't known.
The maintainer turned down the `io.Pipe` change to `KeepEarlyAnswer` (a
goroutine and a copy on every proxied request with a body) and asked to
measure first.

## What changed (test-only)

- `netd/upstream_early_trace_test.go` (new): per-POST timeline recorder.
  - client: httptrace (get/got conn, connect, wrote headers, wrote request,
    first response byte) and body reads (first read, each 64 KiB, gaps of
    100 ms or more, end, close);
  - proxy: handler in/out, inbound body reads (same detail), 503 header and
    first body write, via a wrapping handler around `UnixUpstream`;
  - upstream: got headers, body bytes read, closed.
  An `X-Early-Trace` header ties the proxy and upstream events to the POST.
- `TestKeepEarlyAnswerNoAnswer` uses it. Over 5 s it fails with the
  timeline in the message (the bound is unchanged); over 1 s it logs it.
- No production code changed.

## Tests

- `go test ./netd/ -run TestKeepEarlyAnswer -count=50`: ok
- `go test -race ./netd/ -run TestKeepEarlyAnswer -count=50 -cpu 1,2`: ok
- Timeline output checked by temporarily logging every POST.

## Next

When it fails again, read the timeline: a gap between the client's body
reads (caller-side TCP stall) versus between the upstream's close and the
proxy's 503 tells whether the earlier investigator's write-loop theory
(the 503 waits on the caller's next body bytes) holds.
