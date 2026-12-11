Last update: 2026-12-10 PT. #784 option 2: shutdown before close on macOS accept paths.

## What

On macOS, Go's accept sets close-on-exec in a second syscall, so a child
forked in that gap inherits the accepted socket, and close leaves the peer
half-open until the child exits (#784, found in #429 / PR #781).

New package `internal/shutconn`:

- `Listener(ln)`: on macOS wraps ln so that closing an accepted conn calls
  `shutdown(SHUT_RDWR)` first; elsewhere returns ln unchanged (Linux uses
  accept4(SOCK_CLOEXEC), and its conns keep their concrete types).
- `Conn(c)` / `Close(c)`: the same for a single conn, on every OS.
- The wrapper keeps `CloseWrite`, `CloseRead`, `SyscallConn` and `ReadFrom`.

Applied (one line each) to the OS-socket listeners in processes that start
children: hostd's per-instance egress and host-API sockets (workerd), the
node egress proxy and the node forwarder, the DO bucket proxy, hostd's push
socket, `mgmt.ListenUnix` (tw up runs mgmt next to hostd), tw-netd's egress
and ctl sockets, tw dev's proxy and caller proxies, and the VZ vsock conns
hostd receives over SCM_RIGHTS (same gap: recvmsg, then CloseOnExec).
`hostd/nodelisten.go`'s forwarder now calls `CloseWrite` through an
interface instead of asserting `*net.TCPConn`.

Not wrapped: tsnet listeners (netstack, no OS fd), the Linux-only Landlock
loopback listeners and VM helper sockets, and tw dev's console/inspector UI
listeners.

## Tests

`internal/shutconn/shutconn_test.go` dups the accepted fd (what a child
forked in the gap holds): a plain Close leaves the peer without EOF
(TestInheritedSocketHalfOpen), and a conn from `Listener` (darwin only) or
`Close` gives EOF promptly, over TCP and unix sockets.

- `go test -count=5 ./internal/shutconn`: ok
- `make lint`: ok
- `make test` (mbp-test.sh): all ok except `TestUpgradePlanGolden` in
  cmd/tw on mbp; it passes locally (`go test ./cmd/tw`, full package: ok),
  and the change doesn't touch upgrade planning.
- `make changes-check`: ok (no upgrade-relevant paths).
- Skipped: `make e2e-compat` (optional; not run in this wave).
