# dp-rt-tcp-778: an outbound TCP workload in the routing loop (#778)

## What

`e2e/dataplane` routing loop gains `rt-tcp` (`testdata/routing/tcp`,
`routing_tcp_test.go`): a Durable Object that holds `connect()` tunnels to
a peer the harness runs on `rt-rec`. `rt-cli` asks the object for a tunnel
with a streaming request that keeps it open; the peer sends a numbered
line every 200 ms and the object answers each with its (host, epoch). The
object also writes a short line of its own every second, stamped with when
it wrote it.

- N1 covers rt-tcp: answers (judged by when the peer sent the line), the
  object's own lines (judged by when it wrote them), and `probe-tcp`.
- N5 holds each tunnel to the WebSocket rules (`checkN5Conns`).
- N6 reports `tcp` availability; N0 waits for rt-tcp to answer.
- `routing` scenario's workloads: `rt-a`, `rt-b`, `rt-tcp`, `rt-ws`.

The answers alone did not catch #769: the peer's lines sent during the
stall sit in its own TCP retransmit backoff, so few reach the stopped
host before resume. Without #777's wrapper and before the object wrote
on its own, seed 1 passed; the object's own writes are what the bug lets
out. They are short and once a second so a whole stall fits the local
socket buffers (at 200 ms the writes stopped ~14 s into the stall).

## Results

| Run | Result |
|---|---|
| #777's wrapper removed, narrow (`TW_DP_FAULTS=pause-hostd-takeover TW_DP_WORKLOADS=rt-tcp`, 2 min) seeds 1, 2, 3 | **N1 fail on every seed**: 24, 51 and 150 stale (seed 3: 105 answers + 45 pushes) |
| master, narrow seeds 1, 2, 3 | pass, 0 stale |
| master, `make e2e-dataplane-routing` seeds 1, 2, 3 (4 min, all faults; rt-tcp hit by pause-hostd-takeover, cut-takeover, pause-short) | pass, 0 stale |

`make lint`: pass. `make test`: pass (local; mbp was unreachable).
