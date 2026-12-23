# headscale-recheck-738

Re-check of #738 (stock clients of different minors can't handshake on
Headscale) on the new Headscale patches, 2026-12-22.

## Finding

Fixed upstream in Headscale v0.29.8 (juanfont/headscale#3724: each peer now
carries its own capability version). v0.29.9 (latest) keeps it fixed.

Stock clients only (no tailworks), 20 pings over the tailnet:

| Headscale | client A | client B | loss | tailscale status |
| --- | --- | --- | --- | --- |
| v0.29.7 | 1.104.7 | 1.106.4 | 100% | tx 312 rx 0 |
| v0.29.7 | 1.106.4 | 1.106.4 | 0% | rx 3852 |
| v0.29.8 | 1.104.7 | 1.106.4 / 1.106.6 (both directions) | 0% | rx 2748 |
| v0.29.8 | 1.106.4 / 1.106.6 | 1.106.6 | 0% | rx 3852 |
| v0.29.9 | 1.104.7 | 1.106.4 / 1.106.6 (both directions) | 0% | rx 2748 |
| v0.29.9 | 1.106.4 / 1.106.6 | 1.106.6 | 0% | rx 3852 |

(1.106.7 has no Docker image; 1.106.6 is the newest.)

## Change

- Headscale pin v0.29.7 -> v0.29.9 (e2e fixture, Makefile, release.yml,
  demo-headscale.sh).
- `e2e/headscale/stock-client.txt` adds tailscale/tailscale:v1.104.7 (N-1)
  after v1.106.4, so the gate covers the cross-minor case.
- docs/headscale.md, docs/RELEASING.md, go.mod and test comments updated.

## Tests

See the PR body.
