Last update: 2026-12-10 PT. #572 recurred: the stall fence now closes a stateful workload's open WebSockets too.

# fence-ws-572 (#572, reopened)

## Root cause

Nightly run 48604324216 (`e2e-dataplane-routing`, seed 20261210, Linux),
fault `pause-hostd-takeover` of `rt-ws` on h3 (hostd SIGSTOPped, workerd
kept running). From the artifact:

- h3 resumed at about 17:33:10.65Z.
- The ws clients' 16 stale answers (frames sent 17:33:07.59 to 10.60,
  while hostd was stopped) were *received* at 17:33:10.785 to .795.
- h3 saw the revoke at 10.805 (`lease revoked; fencing workload`) and
  reset the flows at 10.862 (`object killed … flows_aborted=16`).

So the answers came in the ~150 ms between SIGCONT and the first
heartbeat's revoke, not during the post-revoke drain that the first fix
(#579, `closeNodes` before workerd stops) closed. The frames had queued in
hostd's netstack during the pause; on resume, `httputil.ReverseProxy`'s
upgrade copier relayed them to the old copy, which answered at epoch 1.
The #501 stall fence (`stallFenced`) gates each new request but frames on
an already-upgraded connection are not requests. It's intermittent because
it depends on the clients' TCP retransmit backoff landing in that window.

#735 (stable `tw-<workload>` node names) plays no part: the answers came
from h3 on sockets opened before the pause.

## Fix

`hostd/stallfenceconn.go`: ingress wraps a stateful workload's
ResponseWriter; a hijacked (upgraded) connection asks `stallFence` on every
read and write, and closes when the gate is shut. A frame that waited out a
stall is dropped (it reaches no copy) and nothing more is relayed either
way. A pass holds until the last heartbeat is FenceAfter old, so the normal
path costs one monotonic clock read per read/write. Stateless workloads
aren't wrapped. `stallFenced` now shares its logic with `stallFence`.

Regression: `TestStallFenceOpenConnections` (internal, deterministic, 2.2 s):
fails without the wrap (queued frame and the copy's own frame relayed, the
frame reached the copy), passes with it; the stateless connection keeps
serving.

## Tests

- `go test ./hostd/ -run 'TestStallFence|TestFenceClosesOpenWebSockets'`:
  pass (also `-race -count=3` for the stall tests).
- Narrow loop `TW_DP_FAULTS=pause-hostd-takeover TW_DP_WORKLOADS=rt-ws`,
  seeds 1, 2, 3 (macOS): 3/3 pass, N1 0 stale answers, 5 takeovers each.
  The new gate fired on resume in each (`closing an open connection of a
  fenced workload`, e.g. 37 ms before the revoke).
- `make e2e-dataplane-routing` (full routing scenario), seeds 20261210 (the
  failing one), 20261211, 7 (macOS): 3/3 pass, N1 0 stale answers; the gate
  fired 6, 3 and 3 times.
- `make test`: ok. `make lint`: ok. `make changes-check`: ok (nothing upgrade-relevant).

## Left

- #769: the same gap for a stateful workload's open *egress* TCP tunnels
  (CONNECT, `hostd/connect.go`), found by reading; same fix with `stallConn`.
