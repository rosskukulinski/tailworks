Last update: 2026-12-10 PT. #429 root cause found and fixed in the test harness.

# flaky-netd-429: TestKeepEarlyAnswerNoAnswer 12 s POST (#429)

## Cause

Not a netd latency bug. On macOS, Go's `accept` sets close-on-exec in a
second syscall without holding `syscall.ForkLock`
(`internal/poll/sys_cloexec.go`, "no use of ForkLock here"). A child forked
in that window inherits the accepted socket. In `netd`'s tests the
upstream (`rawUpstream`) accepts in-process while parallel tests fork
workerd. When the leak hits, the upstream's `c.Close()` drops only its own
descriptor; the socket stays open in the workerd child, so the proxy sees
no EOF/EPIPE until that child exits. 12.03 s is exactly the lifetime of
`TestWorkerdKeepsIdleConnLongerThanUpstream`'s workerd
(`UpstreamIdleTimeout` + 2 s), which is the only workerd in the package
that lives that long. Linux uses `accept4(SOCK_CLOEXEC)`, so CI never sees it.

## Fix

`rawUpstreamConn` (netd/upstream_early_test.go): the upstream's Close
shuts the socket down in both directions before closing the descriptor.
`shutdown` acts on the socket, not the descriptor, so the proxy sees the
close at once whoever else holds a copy. The 5 s bound stays: it is the
behaviour under test.

## Repro, before and after

Scratch test (not committed): 8 goroutines POST 200 KiB through
`UnixUpstream` to an upstream that reads 1000 bytes and closes, for 20 s,
while 4 goroutines fork `/bin/sleep 2` every ms.

| run | POSTs | forks | POSTs > 1 s | non-503 |
| --- | --- | --- | --- | --- |
| plain Close | 4394 | 4337 | 60 | 0 |
| shutdown + Close | 15233 | 3249 | 0 | 0 |
| plain Close | 3383 | 4446 | 66 | 0 |
| shutdown + Close | 18348 | 3474 | 0 | 0 |

Each slow POST took the child's lifetime (2 s; 3.02 s with a workerd
child started via `nettest.StartWorkerd` and stopped after 3 s).

## Tests

- `go test ./netd/ -run 'TestKeepEarlyAnswer|TestUnixUpstreamEarlyAnswer' -count=20 -race`: ok
- `make lint`: ok (after merging origin/master)
- `make test`: ok (local; mbp unreachable)

## Follow-up for the maintainer

The same race applies to production Go processes on macOS that accept on a
real socket and fork children (hostd accepts workerd's egress unix socket
and starts workerd). A leaked conn would stay half-open until the child
that inherited it exits. Rare (needs a fork inside the accept window) and
macOS only. Not changed here.
