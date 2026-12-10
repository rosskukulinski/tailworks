Last update: 2026-12-10 PT. #769: the stall fence closes a stateful workload's open egress TCP tunnels.

# fence-egress-769 (#769)

Follows #572 / PR #774 (`status/fence-ws-572.md`).

## What

The #501 stall fence refuses a stateful workload's *new* egress, but an
egress TCP tunnel that was already open (connect() in `hostd/connect.go`,
the Node tier's CONNECT in `hostd/node.go`) kept relaying. When hostd alone
was stopped past the lease, bytes an object wrote into the tunnel meanwhile
went out on resume, before the first heartbeat brought the revoke.

Fix: `stallFenceTunnel` (`hostd/stallfenceconn.go`) wraps the netd-dialled
conn in `stallConn` for a workload that fences, at both call sites. Every
read and write asks `stallFence` (one monotonic clock read on the normal
path) and the tunnel closes once the gate is shut. `stallConn` gained a
`CloseWrite` passthrough for splice's half-close. Stateless workloads are
not wrapped.

## Tests

- `TestStallFenceOpenTunnels` (internal, deterministic, ~2.3 s): fails
  without the wrap (the object's queued bytes go out, the far side's reach
  the object), passes with it; a stateless tunnel keeps going. Also
  `-race -count=3` with the other stall tests: ok.
- `go test ./hostd/ -run 'TestTCPEgress|TestFenceClosesOpenWebSockets'`: ok
  (real connect() through workerd, netd and the wrapper, including
  half-close and kill).
- `make test-node` (Node tier CONNECT tunnels): ok.
- No e2e/dataplane suite exercises connect(), under a stall or otherwise,
  so none applies. `make e2e-compat` needs tailnet credentials: skipped.
